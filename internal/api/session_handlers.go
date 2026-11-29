// 会话轮次查询与「续接会话」接口。
//
// 用户需求：
//  1. 会话历史记录；问题 + 反馈结果   → GET /api/sessions/:id/turns
//  2. 客户端掉线可选择 session 会话继续 → POST /api/sessions/:id/resume
//  3. 多端口设置会话保持              → 所有会话按 ID 存于服务端，任意端口/窗口都能附加
package api

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fusionagent/internal/db"
)

// handleSessionTurns 查询某会话的轮次（问题 + 反馈结果）。
// GET /api/sessions/:id/turns?limit=&offset=&q=
func (s *Server) handleSessionTurns(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"items": []interface{}{}, "total": 0})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	// 带关键词走搜索（跨轮次），否则分页列举
	if kw := strings.TrimSpace(q.Get("q")); kw != "" {
		items, err := s.db.SearchTurns(id, kw, limit)
		if err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]interface{}{"items": items, "total": len(items), "q": kw})
		return
	}

	items, total, err := s.db.ListTurns(id, limit, offset)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"items": items, "total": total, "limit": limit, "offset": offset,
	})
}

// handleSessionResume 返回「续接该会话」所需的信息。
//
// 语义：
//   - 若服务端该会话仍存活（PTY 在跑），返回 alive=true，前端直接重新附加 WebSocket
//     即可继续交互（断线不丢）
//   - 若已结束，返回 alive=false + 可续接方式（Agent 自己的 resume 命令），
//     并把上一轮问题/回答带回去，便于用户「接着上次的话题」
//
// POST /api/sessions/:id/resume
func (s *Server) handleSessionResume(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}

	// 该会话当前是否还活着（服务端保活，与浏览器是否连着无关）
	alive := false
	var info map[string]interface{}
	if sess, ok := s.terms.Get(id); ok {
		alive = sess.Running()
		i := sess.Info()
		info = map[string]interface{}{
			"id": i.ID, "agentId": i.AgentID, "agentName": i.AgentName,
			"model": i.Model, "dir": i.Dir, "status": i.Status,
		}
	}

	out := map[string]interface{}{
		"sessionId": id,
		"alive":     alive,
		"info":      info,
	}

	// 带上最后一轮，方便「接着上次的话题」
	if s.db != nil {
		if sess, err := s.db.GetSession(id); err == nil {
			out["session"] = sess
		}
		if turns, total, err := s.db.ListTurns(id, 1, 0); err == nil && total > 0 {
			// 取最后一轮（轮次按 seq 升序返回，这里限制 limit=1 拿最新一条更准确）
			last, _, err2 := s.db.ListTurns(id, 1, maxInt(total-1, 0))
			if err2 == nil && len(last) > 0 {
				out["lastTurn"] = last[0]
			} else if len(turns) > 0 {
				out["lastTurn"] = turns[0]
			}
		}
	}

	// 若已结束，给出该 Agent 自身的 resume 命令（尽力而为，识别不了的给通用说明）
	if !alive {
		if h := resumeHint(s, id); h != "" {
			out["resumeHint"] = h
		}
	}
	s.auditReq(r, "session.resume", id, map[string]interface{}{"alive": alive}, "ok", 0)
	writeJSON(w, 200, out)
}

// resumeHint 依据会话所用 Agent 给出「在新终端里接着聊」的命令提示。
func resumeHint(s *Server, sessionID string) string {
	if s.db == nil {
		return ""
	}
	sess, err := s.db.GetSession(sessionID)
	if err != nil {
		return ""
	}
	agentID := sess.AgentID
	switch agentID {
	case "claude-code":
		return "claude --continue"
	case "codex":
		return "codex resume"
	case "kimi-code":
		return "kimi -r <session_id>"
	case "gemini-cli", "antigravity-key":
		return "gemini --resume"
	case "":
		return ""
	}
	if sess.Dir != "" {
		return "在 " + filepath.Base(sess.Dir) + " 目录重新启动 " + agentID + " 即可（多数 Agent 支持 --continue / resume）"
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// handleSessionsWithTurns 扩展版会话列表：附带每个会话的轮次数与最后一轮摘要，
// 供「会话历史」页直接展示「问题 + 反馈结果」。
// GET /api/sessions?withTurns=1
func (s *Server) handleSessionsWithTurns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"items": []interface{}{}, "total": 0})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := s.db.ListSessions(q.Get("agentId"), q.Get("q"), limit, offset)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}

	type row struct {
		db.TerminalSession
		TurnCount int             `json:"turnCount"`
		LastTurn  *db.SessionTurn `json:"lastTurn,omitempty"`
		Alive     bool            `json:"alive"`
	}
	out := make([]row, 0, len(items))
	for _, it := range items {
		rw := row{TerminalSession: it}
		if _, n, err := s.db.ListTurns(it.ID, 1, 0); err == nil {
			rw.TurnCount = n
			if n > 0 {
				if last, _, e := s.db.ListTurns(it.ID, 1, n-1); e == nil && len(last) > 0 {
					rw.LastTurn = &last[0]
				}
			}
		}
		if sess, ok := s.terms.Get(it.ID); ok {
			rw.Alive = sess.Running()
		}
		out = append(out, rw)
	}
	writeJSON(w, 200, map[string]interface{}{
		"items": out, "total": total, "at": time.Now().UTC().Format(time.RFC3339),
	})
}
