// 会话轮次采集：把终端里的「用户输入 → Agent 反馈」配对成可回看的轮次。
//
// 为什么放在 API 层而不是终端层：
//   - 终端层只管 PTY 字节搬运，加业务逻辑会破坏它的纯粹性与既有 90/90 压测；
//   - 轮次采集是「尽力而为」：识别不出来就不记录，绝不阻塞终端 I/O。
//
// 采集策略（对 ANSI 输出友好）：
//   - 用户按回车 → 视为一个问题开始；输入行内容即为 question
//   - 之后累积输出 → 去掉 ANSI 控制序列与回显，作为 answer
//   - 空闲 quietGap 无新输出 → 认为该轮结束，落库
//   - 若期间客户端断开，标 detached=1（用于界面区分「掉线时它自己跑完的」）
package api

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// quietGap 超过这个时长没有新输出，认为一轮结束。
	// 太短会把「思考中」误判为结束，太长会让界面迟迟看不到结果。
	turnQuietGap = 2500 * time.Millisecond
	// turnMaxDur 单轮最长时长，超时强制收尾（避免 Agent 卡住导致永不落库）。
	turnMaxDur = 10 * time.Minute
)

// ansiRe 匹配常见 ANSI 转义序列（颜色、光标移动、OSC 等）。
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Z0-9]|\x1b\[[0-9;]*m`)

// stripANSI 去掉控制序列，便于入库与前端展示。
func stripANSI(s string) string {
	out := ansiRe.ReplaceAllString(s, "")
	// 去掉退格与回车造成的覆盖残留（保守处理，只清理控制字符）
	out = strings.ReplaceAll(out, "\r", "")
	out = strings.Map(func(r rune) rune {
		if r == '\b' || (r < 0x20 && r != '\n' && r != '\t') {
			return -1
		}
		return r
	}, out)
	return out
}

// turnRecorder 采集一个终端会话的轮次。
type turnRecorder struct {
	srv       *Server
	sessionID string

	mu       sync.Mutex
	curID    int64  // 当前轮次的库内 ID（0 表示没有进行中的轮次）
	question string // 当前问题
	answer   strings.Builder
	inputBuf string // 尚未回车的输入
	started  time.Time
	detached bool

	timer *time.Timer

	// 会话级累计
	seq int
}

func newTurnRecorder(srv *Server, sessionID string) *turnRecorder {
	r := &turnRecorder{srv: srv, sessionID: sessionID, seq: 1}
	if srv.db != nil {
		if n, err := srv.db.NextTurnSeq(sessionID); err == nil && n > 0 {
			r.seq = n
		}
	}
	return r
}

// OnInput 处理用户按键流：识别回车提交问题。
// 注意：终端里方向键、Tab 等也会以字节形式到达，这里只做「尽力识别」，
// 识别不到就当普通输入累积，不影响终端本身。
func (r *turnRecorder) OnInput(data string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, ch := range data {
		switch ch {
		case '\r', '\n':
			q := strings.TrimSpace(r.inputBuf)
			r.inputBuf = ""
			if q != "" {
				r.beginTurnLocked(q)
			}
		case 0x7f, 0x08: // 退格
			if n := len(r.inputBuf); n > 0 {
				r.inputBuf = r.inputBuf[:n-1]
			}
		case 0x1b: // ESC：丢弃当前行（方向键等控制序列，交给终端自己处理）
			r.inputBuf = ""
		default:
			if ch >= 0x20 && ch != 0x7f {
				if len(r.inputBuf) < 2000 {
					r.inputBuf += string(ch)
				}
			}
		}
	}
}

// beginTurnLocked 开始新一轮（调用方须持锁）。
func (r *turnRecorder) beginTurnLocked(question string) {
	// 若上一轮还没收尾（用户连续输入），先把它结掉
	if r.curID != 0 {
		r.finishLocked("interrupted")
	}
	r.question = question
	r.answer.Reset()
	r.started = time.Now()
	r.seq++

	if r.srv.db != nil {
		if id, err := r.srv.db.StartTurn(r.sessionID, r.seq, question); err == nil {
			r.curID = id
		}
	}
	// 兜底：单轮最长时长
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(turnMaxDur, func() { r.finishIfStale(turnMaxDur) })
}

// OnOutput 累积 Agent 反馈。
func (r *turnRecorder) OnOutput(data string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.curID == 0 {
		return // 没有进行中的轮次，输出（如启动 banner）不入轮次
	}
	clean := stripANSI(data)
	if clean == "" {
		return
	}
	r.answer.WriteString(clean)

	// 静默超过阈值即视为本轮结束
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(turnQuietGap, func() { r.finishIfStale(turnQuietGap) })
}

// finishIfStale 在静默超时后收尾；若期间又有输出，计时器已被重置，不会误收。
func (r *turnRecorder) finishIfStale(gap time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.curID == 0 {
		return
	}
	if time.Since(r.started) > turnMaxDur {
		r.finishLocked("timeout")
		return
	}
	// 静默判定：没有新输出已超过 gap（由计时器保证），收尾
	r.finishLocked("done")
}

// finishLocked 落库并清理（调用方须持锁）。
func (r *turnRecorder) finishLocked(status string) {
	if r.curID == 0 {
		return
	}
	answer := strings.TrimSpace(r.answer.String())
	// 去掉与问题重复的回显（很多 CLI 会把输入再打一遍）
	if answer != "" {
		q := strings.TrimSpace(r.question)
		if q != "" && strings.HasPrefix(answer, q) {
			answer = strings.TrimSpace(strings.TrimPrefix(answer, q))
		}
	}
	if r.srv.db != nil {
		_ = r.srv.db.FinishTurn(r.curID, answer, status, r.detached)
	}
	r.curID = 0
	r.question = ""
	r.answer.Reset()
	r.detached = false
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
}

// MarkDetached 客户端断开时调用：本轮标记为「掉线时完成」。
func (r *turnRecorder) MarkDetached() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.curID != 0 {
		r.detached = true
	}
}

// Close 关闭记录器（会话结束时收尾未完成的轮次）。
func (r *turnRecorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finishLocked("interrupted")
}

// ---------- 记录器注册表（按会话 ID） ----------

var (
	recordersMu sync.Mutex
	recorders   = map[string]*turnRecorder{}
)

// recorderFor 取得（或创建）某会话的记录器。
func (s *Server) recorderFor(sessionID string) *turnRecorder {
	recordersMu.Lock()
	defer recordersMu.Unlock()
	if r, ok := recorders[sessionID]; ok {
		return r
	}
	r := newTurnRecorder(s, sessionID)
	recorders[sessionID] = r
	return r
}

// dropRecorder 会话销毁时移除记录器。
func dropRecorder(sessionID string) {
	recordersMu.Lock()
	defer recordersMu.Unlock()
	if r, ok := recorders[sessionID]; ok {
		r.Close()
		delete(recorders, sessionID)
	}
}
