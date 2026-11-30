package agentcore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Session 是一次可保存、可续接、可分叉的对话。
//
// 对应 agy 的会话能力：保存 / 列举 / --continue / --conversation <id> /
// 重命名 / 导出 / 检查点回退 / 上下文压缩。
type Session struct {
	mu sync.Mutex

	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	WorkDir   string    `json:"workDir"`
	Model     string    `json:"model"`
	Mode      Mode      `json:"mode"`

	Messages []Message `json:"messages"`
	// System 是系统提示（含技能与项目说明），不存进 Messages
	System string `json:"-"`

	// Stats
	PromptTokens     int `json:"promptTokens"`
	CompletionTokens int `json:"completionTokens"`
	Turns            int `json:"turns"`

	// Checkpoints 是可回退的上下文快照（只存消息数 + 时间 + 说明）
	Checkpoints []Checkpoint `json:"checkpoints"`
	// Steps 是本轮执行步骤清单（update_steps）。
	//
	// 为什么存在会话上而不是只放 Runtime：Runtime 是「一次连接」的对象，
	// 刷新页面 / 切会话 / 重启面板都会重建它。只放内存的表现是——
	// 进度条刷新后凭空消失（用户以为模型把步骤弄丢了）。落在会话上才跟得上
	// 「切回来还能看到做到哪一步」这个预期（实测：E2E 的真 DOM 断言抓到的）。
	Steps []Step `json:"steps,omitempty"`
	// Compactions 记录压缩历史
	Compactions []Compaction `json:"compactions,omitempty"`
	// ParentID 非空表示这是从某会话分叉出来的
	ParentID string `json:"parentId,omitempty"`
	// Tags 便于检索
	Tags []string `json:"tags,omitempty"`

	// store 用于自动落盘；为空则不持久化
	store *SessionStore
}

// Checkpoint 是一次可回退的上下文快照。
type Checkpoint struct {
	At         string `json:"at"`
	Label      string `json:"label"`
	MessageLen int    `json:"messageLen"`
	// 保留当时的消息副本，便于真正「回退」而不是只回退计数
	Keep int `json:"keepItems"`
}

// Compaction 记录一次上下文压缩。
type Compaction struct {
	At       string `json:"at"`
	Before   int    `json:"before"`
	After    int    `json:"after"`
	Strategy string `json:"strategy"`
	Summary  string `json:"summary,omitempty"`
}

// NewSession 创建新会话。
func NewSession(workDir, model string, mode Mode) *Session {
	return &Session{
		ID:        NewID("s"),
		Title:     "新会话",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		WorkDir:   workDir,
		Model:     model,
		Mode:      mode,
	}
}

// NewID 生成带前缀的短 ID。
func NewID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

// Append 追加一条消息并持久化。
func (s *Session) Append(m Message) {
	s.mu.Lock()
	if m.At == "" {
		m.At = Now()
	}
	s.Messages = append(s.Messages, m)
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// MarkTurn 记录一轮完成的用量。
func (s *Session) MarkTurn(prompt, completion int) {
	s.mu.Lock()
	s.Turns++
	s.PromptTokens += prompt
	s.CompletionTokens += completion
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// Snapshot 返回消息副本。
func (s *Session) Snapshot() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Message, len(s.Messages))
	copy(out, s.Messages)
	return out
}

// Len 返回消息条数。
func (s *Session) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Messages)
}

// SetTitle 重命名会话。
func (s *Session) SetTitle(t string) {
	s.mu.Lock()
	s.Title = strings.TrimSpace(t)
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// AutoTitle 用首条用户消息生成标题。
func (s *Session) AutoTitle() {
	s.mu.Lock()
	if s.Title != "" && s.Title != "新会话" {
		s.mu.Unlock()
		return
	}
	title := ""
	for _, m := range s.Messages {
		if m.Role == "user" && strings.TrimSpace(m.Content) != "" {
			title = firstLine(m.Content, 40)
			break
		}
	}
	if title != "" {
		s.Title = title
		s.UpdatedAt = time.Now()
	}
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Checkpoint 打一个检查点（可回退到该点）。
func (s *Session) Checkpoint(label string) {
	s.mu.Lock()
	s.Checkpoints = append(s.Checkpoints, Checkpoint{
		At: Now(), Label: label, MessageLen: len(s.Messages),
	})
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// Rewind 回退到第 idx 个检查点（0 基）。
func (s *Session) Rewind(idx int) (string, error) {
	s.mu.Lock()
	if idx < 0 || idx >= len(s.Checkpoints) {
		s.mu.Unlock()
		return "", fmt.Errorf("检查点序号超出范围（共 %d 个）", len(s.Checkpoints))
	}
	cp := s.Checkpoints[idx]
	if cp.MessageLen > len(s.Messages) {
		cp.MessageLen = len(s.Messages)
	}
	removed := len(s.Messages) - cp.MessageLen
	s.Messages = s.Messages[:cp.MessageLen]
	// 回退后丢弃该点之后的检查点
	s.Checkpoints = s.Checkpoints[:idx+1]
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
	return fmt.Sprintf("已回退到检查点「%s」（%s），丢弃 %d 条消息", cp.Label, cp.At, removed), nil
}

// Fork 从当前会话分叉出新会话（共享历史，独立继续）。
func (s *Session) Fork() *Session {
	s.mu.Lock()
	msgs := make([]Message, len(s.Messages))
	copy(msgs, s.Messages)
	f := &Session{
		ID:        NewID("s"),
		Title:     s.Title + "（分叉）",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		WorkDir:   s.WorkDir,
		Model:     s.Model,
		Mode:      s.Mode,
		Messages:  msgs,
		Turns:     s.Turns,
		ParentID:  s.ID,
	}
	s.mu.Unlock()
	return f
}

// ExportMarkdown 导出为 Markdown（含元数据与用量）。
func (s *Session) ExportMarkdown() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", s.Title)
	fmt.Fprintf(&sb, "- 会话：`%s`\n- 目录：`%s`\n- 模型：`%s`\n- 模式：`%s`\n- 创建：%s\n- 更新：%s\n- 轮次：%d\n- Token：入 %d / 出 %d\n\n---\n\n",
		s.ID, s.WorkDir, s.Model, s.Mode, s.CreatedAt.Format(time.RFC3339), s.UpdatedAt.Format(time.RFC3339),
		s.Turns, s.PromptTokens, s.CompletionTokens)
	for _, m := range s.Messages {
		switch m.Role {
		case "user":
			// 导出 Markdown 的标题不用 emoji：这份文件会被贴进 issue、PR、文档，
			// 彩色图标在别人的渲染器里可能变成「豆腐块」，纯文字最稳。
			sb.WriteString("## 用户\n\n")
			sb.WriteString(m.Content)
			if len(m.Images) > 0 {
				fmt.Fprintf(&sb, "\n\n（含 %d 张图片）", len(m.Images))
			}
			sb.WriteString("\n\n")
		case "assistant":
			sb.WriteString("## 助手\n\n")
			if m.Content != "" {
				sb.WriteString(m.Content + "\n\n")
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&sb, "> 调用工具 `%s`：`%s`\n\n", tc.Name, oneLine(tc.Args, 300))
			}
		case "tool":
			fmt.Fprintf(&sb, "### 工具结果 `%s`\n\n```\n%s\n```\n\n", m.Name, trimOutput(m.Content, 4000))
		}
	}
	return sb.String()
}

// Adopt 用另一个会话的内容替换自身（原地切换，不复制 mutex）。
//
// 为什么需要：`*sess = *ns` 会复制 sync.Mutex（vet 报错，且真实跑起来
// 可能锁错对象）。这里只搬数据字段，锁与 store 由当前对象保留。
func (s *Session) Adopt(other *Session) {
	if other == nil {
		return
	}
	other.mu.Lock()
	id := other.ID
	title := other.Title
	created := other.CreatedAt
	updated := other.UpdatedAt
	workDir := other.WorkDir
	model := other.Model
	mode := other.Mode
	msgs := make([]Message, len(other.Messages))
	copy(msgs, other.Messages)
	pt, ct, turns := other.PromptTokens, other.CompletionTokens, other.Turns
	cps := make([]Checkpoint, len(other.Checkpoints))
	copy(cps, other.Checkpoints)
	cms := make([]Compaction, len(other.Compactions))
	copy(cms, other.Compactions)
	parent := other.ParentID
	tags := append([]string{}, other.Tags...)
	other.mu.Unlock()

	s.mu.Lock()
	s.ID, s.Title, s.CreatedAt, s.UpdatedAt = id, title, created, updated
	s.WorkDir, s.Model, s.Mode = workDir, model, mode
	s.Messages = msgs
	s.PromptTokens, s.CompletionTokens, s.Turns = pt, ct, turns
	s.Checkpoints, s.Compactions = cps, cms
	s.ParentID, s.Tags = parent, tags
	s.mu.Unlock()
}

// Store 返回绑定的存储（可能为 nil）。
func (s *Session) Store() *SessionStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store
}

// Detach 解绑存储：之后的 Append / MarkTurn / SetTitle 等不再落盘。
//
// 用途：会话被删除时，可能还有一轮对话正在跑（每轮结束都会 Save）。
// 不先解绑的话，删除动作刚落盘就被在跑的 Save 写回来——用户看到
// 「删掉的会话又出现了」，是最难解释的一类问题。
func (s *Session) Detach() {
	s.mu.Lock()
	s.store = nil
	s.mu.Unlock()
}

// Save 立即落盘。
func (s *Session) Save() error {
	st := s.Store()
	if st == nil {
		return nil
	}
	return st.Save(s)
}

// SetModel 切换模型并落盘。
func (s *Session) SetModel(m string) {
	s.mu.Lock()
	s.Model = m
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// SetMode 切换模式并落盘。
func (s *Session) SetMode(m Mode) {
	s.mu.Lock()
	s.Mode = m
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// SetWorkDir 切换工作目录并落盘。
func (s *Session) SetWorkDir(dir string) {
	s.mu.Lock()
	s.WorkDir = dir
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// SetSteps 记录本轮步骤清单并落盘（与 SetModel/SetMode 同一套保存路径）。
func (s *Session) SetSteps(steps []Step) {
	s.mu.Lock()
	s.Steps = steps
	s.UpdatedAt = time.Now()
	store := s.store
	s.mu.Unlock()
	// 落盘放在锁外：SessionStore.Save 自己会加锁，嵌套会死锁。
	if store != nil {
		_ = store.Save(s)
	}
}

// Clear 清空上下文（保留会话 ID 与元数据）。
func (s *Session) Clear() {
	s.mu.Lock()
	s.Messages = nil
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
}

// CheckpointList 返回检查点副本。
func (s *Session) CheckpointList() []Checkpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Checkpoint, len(s.Checkpoints))
	copy(out, s.Checkpoints)
	return out
}

// ---------- 持久化 ----------

// SessionStore 把会话存到 ~/.fusion/sessions/<id>.json。
type SessionStore struct {
	Dir string
	mu  sync.Mutex
}

// DefaultSessionStore 返回默认存储位置。
func DefaultSessionStore() *SessionStore {
	return &SessionStore{Dir: filepath.Join(Home(), "sessions")}
}

// Save 落盘。
func (st *SessionStore) Save(s *Session) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := os.MkdirAll(st.Dir, 0o700); err != nil {
		return err
	}
	s.mu.Lock()
	s.store = nil
	b, err := json.MarshalIndent(s, "", "  ")
	s.store = st
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := filepath.Join(st.Dir, s.ID+".json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(st.Dir, s.ID+".json"))
}

// Load 读入一个会话。
func (st *SessionStore) Load(id string) (*Session, error) {
	b, err := os.ReadFile(filepath.Join(st.Dir, id+".json"))
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	s.store = st
	return &s, nil
}

// Attach 把一个会话绑定到本存储（新会话自动落盘）。
func (st *SessionStore) Attach(s *Session) {
	s.mu.Lock()
	s.store = st
	s.mu.Unlock()
}

// SessionMeta 是会话列表项。
type SessionMeta struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	WorkDir   string `json:"workDir"`
	Model     string `json:"model"`
	Mode      string `json:"mode"`
	UpdatedAt string `json:"updatedAt"`
	CreatedAt string `json:"createdAt"`
	Turns     int    `json:"turns"`
	Messages  int    `json:"messages"`
	ParentID  string `json:"parentId,omitempty"`
}

// List 列出全部会话（按更新时间倒序）。
func (st *SessionStore) List() ([]SessionMeta, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	entries, err := os.ReadDir(st.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SessionMeta{}, nil
		}
		return nil, err
	}
	out := []SessionMeta{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(st.Dir, e.Name()))
		if err != nil {
			continue
		}
		var s Session
		if json.Unmarshal(b, &s) != nil {
			continue
		}
		out = append(out, SessionMeta{
			ID: s.ID, Title: s.Title, WorkDir: s.WorkDir, Model: s.Model, Mode: string(s.Mode),
			UpdatedAt: s.UpdatedAt.Format(time.RFC3339), CreatedAt: s.CreatedAt.Format(time.RFC3339),
			Turns: s.Turns, Messages: len(s.Messages), ParentID: s.ParentID,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, nil
}

// Latest 返回最近更新的会话 ID（--continue 用）。
func (st *SessionStore) Latest(workDir string) (string, bool) {
	items, err := st.List()
	if err != nil {
		return "", false
	}
	for _, it := range items {
		if workDir == "" || samePath(it.WorkDir, workDir) {
			return it.ID, true
		}
	}
	return "", false
}

// Delete 删除会话。
func (st *SessionStore) Delete(id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return os.Remove(filepath.Join(st.Dir, id+".json"))
}

// DeleteMany 批量删除会话，返回真正删掉的 ID 与失败项。
//
// 为什么不让调用方循环调用 Delete：每次都要抢一次互斥锁并做一次路径拼接，
// 而「批量清理」是面板上很常见的动作（一次删十几条）。集中在一把锁里做，
// 既少加锁也保证「列出来的失败项」与实际文件系统状态一致。
//
// 单个 ID 不存在不算致命错误：批量删除的语义是「让这些会话消失」，
// 会话本来就不在，目标已经达成，放进 missing 由调用方决定怎么提示。
func (st *SessionStore) DeleteMany(ids []string) (deleted []string, missing []string, failed map[string]string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	failed = map[string]string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
			// 防御：ID 会被拼进文件路径，绝不允许穿越目录
			failed[id] = "非法的会话 ID"
			continue
		}
		path := filepath.Join(st.Dir, id+".json")
		err := os.Remove(path)
		switch {
		case err == nil:
			deleted = append(deleted, id)
		case os.IsNotExist(err):
			missing = append(missing, id)
		default:
			failed[id] = err.Error()
		}
	}
	return deleted, missing, failed
}

func samePath(a, b string) bool {
	ca, _ := filepath.Abs(a)
	cb, _ := filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}

// ---------- 上下文压缩 ----------

// Compact 压缩上下文：保留系统要点、最近消息，把中间部分替换为摘要。
//
// 吸收 agy 的做法：不删掉「最近一轮完整工具链」，只把更早的对话折叠成摘要，
// 避免压缩后模型「忘记刚才在做什么」。
func (s *Session) Compact(keepRecent int, strategy string) string {
	s.mu.Lock()
	msgs := s.Messages
	if keepRecent <= 0 {
		keepRecent = 12
	}
	if len(msgs) <= keepRecent+2 {
		s.mu.Unlock()
		return fmt.Sprintf("上下文只有 %d 条消息，暂不需要压缩", len(msgs))
	}
	// 找到安全的切分点：不要把「assistant 工具调用」和它的 tool 结果拆开
	cut := len(msgs) - keepRecent
	for cut > 0 {
		m := msgs[cut]
		if m.Role != "tool" {
			break
		}
		cut--
	}
	if cut <= 0 {
		s.mu.Unlock()
		return "没有可压缩的历史（最近消息本身就是完整一轮）"
	}
	older := msgs[:cut]
	recent := msgs[cut:]

	summary := summarizeMessages(older)
	compactMsg := Message{
		Role: "user",
		Content: fmt.Sprintf("<COMPACTED_HISTORY>\n以下是本会话较早内容的压缩摘要（原始 %d 条消息已折叠）：\n\n%s\n</COMPACTED_HISTORY>",
			len(older), summary),
		At:         Now(),
		Compressed: true,
	}
	out := append([]Message{compactMsg}, recent...)
	before := len(s.Messages)
	s.Messages = out
	s.Compactions = append(s.Compactions, Compaction{
		At: Now(), Before: before, After: len(out), Strategy: strategy, Summary: oneLine(summary, 200),
	})
	s.UpdatedAt = time.Now()
	st := s.store
	s.mu.Unlock()
	if st != nil {
		_ = st.Save(s)
	}
	return fmt.Sprintf("已压缩上下文：%d → %d 条消息（策略：%s）", before, len(out), strategy)
}

// summarizeMessages 用启发式方式抽取要点：用户诉求、改过的文件、跑过的命令、结论。
// 不调用模型，保证压缩一定成功且不花 token。
func summarizeMessages(msgs []Message) string {
	var users, files, commands, conclusions []string
	toolCount := 0
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if !m.Compressed && strings.TrimSpace(m.Content) != "" {
				users = append(users, "· "+firstLine(m.Content, 160))
			}
		case "assistant":
			for _, tc := range m.ToolCalls {
				toolCount++
				switch tc.Name {
				case "write_file", "edit_file", "multi_edit":
					path := jsonField(tc.Args, "path")
					if path != "" {
						files = appendUnique(files, path)
					}
				case "run_command":
					cmd := jsonField(tc.Args, "command")
					if cmd != "" {
						commands = appendUnique(commands, firstLine(cmd, 120))
					}
				}
			}
			if strings.TrimSpace(m.Content) != "" {
				conclusions = append(conclusions, "· "+firstLine(m.Content, 200))
			}
		}
	}
	var sb strings.Builder
	if len(users) > 0 {
		sb.WriteString("用户诉求：\n")
		sb.WriteString(strings.Join(lastN(users, 8), "\n") + "\n\n")
	}
	if len(files) > 0 {
		sb.WriteString("涉及文件：\n")
		for _, f := range lastN(files, 20) {
			sb.WriteString("· " + f + "\n")
		}
		sb.WriteString("\n")
	}
	if len(commands) > 0 {
		sb.WriteString("执行过的命令：\n")
		for _, c := range lastN(commands, 12) {
			sb.WriteString("· " + c + "\n")
		}
		sb.WriteString("\n")
	}
	if len(conclusions) > 0 {
		sb.WriteString("助手结论（节选）：\n")
		sb.WriteString(strings.Join(lastN(conclusions, 6), "\n") + "\n")
	}
	if toolCount > 0 {
		fmt.Fprintf(&sb, "\n（期间共 %d 次工具调用）\n", toolCount)
	}
	if strings.TrimSpace(sb.String()) == "" {
		return "（较早的对话无实质内容）"
	}
	return strings.TrimSpace(sb.String())
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func lastN(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return list[len(list)-n:]
}

func jsonField(raw, key string) string {
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// SaveTo 把会话写成文件（导出为 JSON）。
func (s *Session) SaveTo(path string) error {
	s.mu.Lock()
	s.store = nil
	b, err := json.MarshalIndent(s, "", "  ")
	s.store = nil
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// ExportJSON 返回会话 JSON 文本。
func (s *Session) ExportJSON() string {
	s.mu.Lock()
	s.store = nil
	b, _ := json.MarshalIndent(s, "", "  ")
	s.mu.Unlock()
	return string(b)
}
