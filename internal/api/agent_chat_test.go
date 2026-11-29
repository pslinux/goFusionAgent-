package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fusionagent/internal/config"
)

// stubUpstream 起一个假的 OpenAI 兼容上游（SSE），并按脚本回放。
func stubUpstream(t *testing.T, script func(n int) string) (*httptest.Server, *int) {
	t.Helper()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "text/event-stream")
		body := []byte(script(n))
		// 支持「一次返回多个 data: 片段」
		for _, part := range strings.Split(string(body), "\n\n") {
			if strings.TrimSpace(part) == "" {
				continue
			}
			fmt.Fprint(w, part+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func sseJSON(v any) string {
	b, _ := json.Marshal(v)
	return "data: " + string(b)
}

func textChunk(s string) string {
	return sseJSON(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": s}}}})
}

// withStubProvider 把面板唯一提供方指向 stub 上游，并返回还原函数。
func withStubProvider(t *testing.T, srv *Server, baseURL string) {
	t.Helper()
	cfg := srv.store.Get()
	cfg.Gateway.Providers = []config.Provider{{
		ID: "stub", Name: "Stub", BaseURL: baseURL, APIKey: "sk-stub",
		Models: []string{"stub-model"}, Enabled: true, Protocol: "openai", Priority: 0,
	}}
	cfg.Gateway.Default = "stub"
	cfg.Gateway.Token = "tok"
	cfg.Gateway.InjectEnv = true
	srv.store.Set(cfg)
	if err := srv.store.Save(); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	t.Setenv("FUSION_HOME", t.TempDir())
}

// readSSE 把请求的 SSE 响应解析成事件列表。
func readSSE(t *testing.T, handler http.Handler, method, path string, body any) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf.Write(b)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%s %s → %d：%s", method, path, rec.Code, rec.Body.String())
	}
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(rec.Body.String()))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var e map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func eventTypes(events []map[string]any) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, fmt.Sprint(e["type"]))
	}
	return out
}

func joinedText(events []map[string]any) string {
	var sb strings.Builder
	for _, e := range events {
		if e["type"] == "text" {
			sb.WriteString(fmt.Sprint(e["text"]))
		}
	}
	return sb.String()
}

// TestAgentChatStreamBasic 验证网页会话的 SSE 流式回答（含 session / end 事件）。
func TestAgentChatStreamBasic(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string {
		return textChunk("你好，") + "\n\n" + textChunk("我是 Fusion Agent") + "\n\ndata: [DONE]"
	})
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)

	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	events := readSSE(t, mux, http.MethodPost, "/api/agent/chat", map[string]any{
		"dir": dir, "prompt": "在吗",
	})
	types := eventTypes(events)
	if types[0] != "session" {
		t.Fatalf("首个事件应为 session，实际 %v", types)
	}
	if types[len(types)-1] != "end" {
		t.Fatalf("最后应为 end，实际 %v", types)
	}
	if !strings.Contains(joinedText(events), "我是 Fusion Agent") {
		t.Fatalf("文本流缺失：%v", events)
	}
	// end 里要有 sessionId 与统计
	last := events[len(events)-1]
	var tail map[string]any
	if err := json.Unmarshal([]byte(fmt.Sprint(last["text"])), &tail); err != nil {
		t.Fatalf("end 事件负载不是 JSON: %v", last["text"])
	}
	if tail["sessionId"] == "" || tail["messages"] == nil {
		t.Fatalf("end 缺少字段: %+v", tail)
	}
}

// TestAgentChatToolCallFlow 验证网页里的工具调用与权限确认交互。
func TestAgentChatToolCallFlow(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string {
		if n == 1 {
			return sseJSON(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": 0, "id": "c1", "type": "function",
					"function": map[string]any{"name": "write_file", "arguments": `{"path":"out.txt","content":"hi"}`},
				}},
			}}}}) + "\n\ndata: [DONE]"
		}
		return textChunk("写好了") + "\n\ndata: [DONE]"
	})
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	// 先创建会话（拿 sessionId），以便在另一个请求里回传确认
	createReq := httptest.NewRequest(http.MethodPost, "/api/agent/sessions",
		strings.NewReader(mustJSON(map[string]any{"dir": dir})))
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != 200 {
		t.Fatalf("创建会话失败: %d %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	if created.SessionID == "" {
		t.Fatalf("未返回 sessionId")
	}

	// 用 goroutine 发起对话（会阻塞在确认），再从「网页」回传 approve
	type sseResult struct{ events []map[string]any }
	done := make(chan sseResult, 1)
	go func() {
		events := readSSE(t, mux, http.MethodPost, "/api/agent/chat", map[string]any{
			"sessionId": created.SessionID, "dir": dir, "prompt": "写个文件",
		})
		done <- sseResult{events}
	}()

	// 等确认请求出现
	var approvalID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c, ok := srv.chats.get(created.SessionID)
		if ok {
			c.mu.Lock()
			for id := range c.pending {
				approvalID = id
			}
			c.mu.Unlock()
		}
		if approvalID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if approvalID == "" {
		t.Fatalf("没有等到权限确认请求")
	}
	appr := httptest.NewRequest(http.MethodPost, "/api/agent/approve",
		strings.NewReader(mustJSON(map[string]any{
			"sessionId": created.SessionID, "id": approvalID, "allow": true, "remember": true,
		})))
	apprRec := httptest.NewRecorder()
	mux.ServeHTTP(apprRec, appr)
	if apprRec.Code != 200 || !strings.Contains(apprRec.Body.String(), `"ok":true`) {
		t.Fatalf("确认失败: %d %s", apprRec.Code, apprRec.Body.String())
	}

	res := <-done
	if !strings.Contains(joinedText(res.events), "写好了") {
		t.Fatalf("最终回答缺失: %v", res.events)
	}
	// 工具确实执行了
	if b, err := os.ReadFile(filepath.Join(dir, "out.txt")); err != nil || string(b) != "hi" {
		t.Fatalf("文件未写入: %q %v", string(b), err)
	}
	// 事件里应有 approval 与 tool
	if !strings.Contains(strings.Join(eventTypes(res.events), ","), "approval") {
		t.Fatalf("事件流缺少 approval: %v", eventTypes(res.events))
	}
}

// TestAgentChatDenyTool 验证拒绝后工具不执行，且模型得到「用户拒绝」。
func TestAgentChatDenyTool(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string {
		if n == 1 {
			return sseJSON(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": 0, "id": "c1", "type": "function",
					"function": map[string]any{"name": "run_command", "arguments": `{"command":"echo should-not-run"}`},
				}},
			}}}}) + "\n\ndata: [DONE]"
		}
		return textChunk("好的，不执行") + "\n\ndata: [DONE]"
	})
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	c, err := srv.ensureChat("", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []map[string]any, 1)
	go func() {
		done <- readSSE(t, mux, http.MethodPost, "/api/agent/chat", map[string]any{
			"sessionId": c.Session.ID, "prompt": "跑个命令",
		})
	}()
	var approvalID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for id := range c.pending {
			approvalID = id
		}
		c.mu.Unlock()
		if approvalID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if approvalID == "" {
		t.Fatalf("没有等到确认请求")
	}
	appr := httptest.NewRequest(http.MethodPost, "/api/agent/approve",
		strings.NewReader(mustJSON(map[string]any{
			"sessionId": c.Session.ID, "id": approvalID, "allow": false,
		})))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, appr)
	if rec.Code != 200 {
		t.Fatalf("确认接口失败: %s", rec.Body.String())
	}
	events := <-done
	// 工具结果里应写明被拒绝
	var toolResult string
	for _, e := range events {
		if e["type"] == "tool_result" {
			toolResult = fmt.Sprint(e["text"])
		}
	}
	if !strings.Contains(toolResult, "拒绝") {
		t.Fatalf("工具结果应写明拒绝，实际 %q（事件 %v）", toolResult, eventTypes(events))
	}
}

// TestAgentSessionsCRUD 验证网页会话的列举/详情/分叉/压缩/检查点/重命名/删除/导出。
func TestAgentSessionsCRUD(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string { return textChunk("ok") + "\n\ndata: [DONE]" })
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	do := func(method, path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			b, _ := json.Marshal(body)
			buf.Write(b)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, created := do(http.MethodPost, "/api/agent/sessions", map[string]any{"dir": dir, "title": "我的会话"})
	if code != 200 {
		t.Fatalf("创建失败: %d %+v", code, created)
	}
	id := fmt.Sprint(created["sessionId"])
	if id == "" || id == "<nil>" {
		t.Fatalf("无 sessionId: %+v", created)
	}

	code, list := do(http.MethodGet, "/api/agent/sessions", nil)
	if code != 200 || list["total"] == nil {
		t.Fatalf("列举失败: %d %+v", code, list)
	}

	// 详情
	code, detail := do(http.MethodGet, "/api/agent/sessions/"+id, nil)
	if code != 200 || detail["sessionId"] != id {
		t.Fatalf("详情失败: %d %+v", code, detail)
	}

	// 重命名
	code, ren := do(http.MethodPost, "/api/agent/sessions/"+id+"/rename", map[string]any{"title": "改过的标题"})
	if code != 200 || ren["title"] != "改过的标题" {
		t.Fatalf("重命名失败: %d %+v", code, ren)
	}
	// 空标题应 400
	if code, _ := do(http.MethodPost, "/api/agent/sessions/"+id+"/rename", map[string]any{"title": "  "}); code != 400 {
		t.Fatalf("空标题应 400，实际 %d", code)
	}

	// 检查点 + 回退
	code, cp := do(http.MethodPost, "/api/agent/sessions/"+id+"/checkpoint", map[string]any{"label": "第一版"})
	if code != 200 {
		t.Fatalf("检查点失败: %d %+v", code, cp)
	}
	code, rw := do(http.MethodPost, "/api/agent/sessions/"+id+"/rewind", map[string]any{"index": 0})
	if code != 200 {
		t.Fatalf("回退失败: %d %+v", code, rw)
	}
	if _, ok := rw["messages"]; !ok {
		t.Fatalf("回退应返回消息: %+v", rw)
	}
	// 越界回退
	if code, _ := do(http.MethodPost, "/api/agent/sessions/"+id+"/rewind", map[string]any{"index": 99}); code != 400 {
		t.Fatalf("越界回退应 400，实际 %d", code)
	}

	// 分叉
	code, fork := do(http.MethodPost, "/api/agent/sessions/"+id+"/fork", nil)
	if code != 200 || fmt.Sprint(fork["parentId"]) != id {
		t.Fatalf("分叉失败: %d %+v", code, fork)
	}
	forkID := fmt.Sprint(fork["sessionId"])
	if forkID == id {
		t.Fatalf("分叉应得到新 ID")
	}

	// 导出
	code, exp := do(http.MethodGet, "/api/agent/sessions/"+id+"/export?format=md", nil)
	if code != 200 || !strings.Contains(fmt.Sprint(exp["content"]), "会话：") {
		t.Fatalf("导出 md 失败: %d %+v", code, exp)
	}
	code, expj := do(http.MethodGet, "/api/agent/sessions/"+id+"/export?format=json", nil)
	if code != 200 || expj["format"] != "json" {
		t.Fatalf("导出 json 失败: %d %+v", code, expj)
	}

	// 删除
	if code, _ := do(http.MethodDelete, "/api/agent/sessions/"+forkID, nil); code != 200 {
		t.Fatalf("删除失败: %d", code)
	}
	if code, _ := do(http.MethodGet, "/api/agent/sessions/"+forkID, nil); code != 404 {
		t.Fatalf("删除后详情应 404，实际 %d", code)
	}
}

// TestAgentSlashCommands 验证面板侧斜杠命令（含错误与未知命令）。
func TestAgentSlashCommands(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string { return textChunk("ok") + "\n\ndata: [DONE]" })
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	do := func(line string) map[string]any {
		b, _ := json.Marshal(map[string]any{"dir": dir, "line": line})
		req := httptest.NewRequest(http.MethodPost, "/api/agent/slash", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	if out := do("/model"); !strings.Contains(fmt.Sprint(out["output"]), "当前模型") {
		t.Fatalf("/model 失败: %+v", out)
	}
	if out := do("/mode plan"); !strings.Contains(fmt.Sprint(out["output"]), "plan") {
		t.Fatalf("/mode plan 失败: %+v", out)
	}
	if out := do("/mode 乱七八糟"); !strings.Contains(fmt.Sprint(out["error"]), "未知模式") {
		t.Fatalf("非法模式应报错: %+v", out)
	}
	if out := do("/help"); !strings.Contains(fmt.Sprint(out["output"]), "/compact") {
		t.Fatalf("/help 输出缺少命令: %+v", out)
	}
	if out := do("/nope"); out["handled"] != false {
		t.Fatalf("未知命令应 handled=false: %+v", out)
	}
	if out := do("/exit"); !strings.Contains(fmt.Sprint(out["output"]), "网页会话") {
		t.Fatalf("/exit 应给出网页提示: %+v", out)
	}
	// /sandbox 与 /config
	if out := do("/sandbox on"); !strings.Contains(fmt.Sprint(out["output"]), "true") {
		t.Fatalf("/sandbox on 失败: %+v", out)
	}
	if out := do("/config"); !strings.Contains(fmt.Sprint(out["output"]), "providers") {
		t.Fatalf("/config 失败: %+v", out)
	}
}

// TestAgentStateAndTools 验证状态与工具清单接口。
func TestAgentStateAndTools(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string { return textChunk("ok") + "\n\ndata: [DONE]" })
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	req := httptest.NewRequest(http.MethodGet, "/api/agent/state?dir="+dir, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("state 失败: %d %s", rec.Code, rec.Body.String())
	}
	var state map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	for _, k := range []string{"sessionId", "model", "mode", "modes", "todos", "tasks", "skills", "mcp", "commands", "models"} {
		if _, ok := state[k]; !ok {
			t.Fatalf("state 缺少 %s: %+v", k, state)
		}
	}
	// 模式列表应是 5 项（吸收 agy 的 default/accept-edits/auto/plan + yolo）
	if modes, _ := state["modes"].([]any); len(modes) != 5 {
		t.Fatalf("模式数量应为 5，实际 %d", len(modes))
	}

	req = httptest.NewRequest(http.MethodGet, "/api/agent/tools?dir="+dir, nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("tools 失败: %d", rec.Code)
	}
	var tools map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &tools)
	items, _ := tools["items"].([]any)
	if len(items) < 15 {
		t.Fatalf("工具应有至少 15 个（吸收 agy 能力），实际 %d", len(items))
	}
	names := map[string]bool{}
	for _, it := range items {
		m, _ := it.(map[string]any)
		names[fmt.Sprint(m["name"])] = true
	}
	for _, want := range []string{
		"read_file", "write_file", "edit_file", "multi_edit", "list_dir", "glob", "grep",
		"run_command", "task_list", "task_output", "task_kill", "todo_write", "todo_read",
		"skill_list", "skill_view", "web_fetch", "web_search", "task_agent", "apply_patch",
	} {
		if !names[want] {
			t.Fatalf("缺少工具 %s（实际 %v）", want, names)
		}
	}
	// 内置工具不应注入网关 Key 等敏感参数
	if strings.Contains(fmt.Sprint(tools), "apiKey") {
		t.Fatalf("tools 接口不应泄露 apiKey")
	}
}

// TestAgentSettingsUpdate 验证设置接口（模式/模型/规则）与权限校验。
func TestAgentSettingsUpdate(t *testing.T) {
	up, _ := stubUpstream(t, func(n int) string { return textChunk("ok") + "\n\ndata: [DONE]" })
	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	do := func(body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/agent/settings", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 先建会话
	c, err := srv.ensureChat("", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := c.Session.ID

	code, out := do(map[string]any{"sessionId": sid, "mode": "accept-edits", "effort": "high", "maxTurns": 33})
	if code != 200 || out["mode"] != "accept-edits" {
		t.Fatalf("更新失败: %d %+v", code, out)
	}
	if c.Runtime.Settings.Effort != "high" || c.Runtime.Settings.MaxTurns != 33 {
		t.Fatalf("设置未生效: %+v", c.Runtime.Settings)
	}
	// 非法模式
	if code, _ := do(map[string]any{"sessionId": sid, "mode": "whatever"}); code != 400 {
		t.Fatalf("非法模式应 400，实际 %d", code)
	}

	// GET 不应回传 API Key 明文
	req := httptest.NewRequest(http.MethodGet, "/api/agent/settings?dir="+dir, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET settings 失败: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-stub") {
		t.Fatalf("settings 接口泄露了 API Key")
	}
	if !strings.Contains(rec.Body.String(), `"hasKey":true`) {
		t.Fatalf("应提供 hasKey 标识: %s", rec.Body.String())
	}
}

// TestAgentConcurrentChatRejected 验证同一会话并发对话被拒（避免上下文错乱）。
func TestAgentConcurrentChatRejected(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-release
		fmt.Fprint(w, textChunk("ok")+"\n\n"+`data: [DONE]`+"\n\n")
	}))
	defer up.Close()
	defer close(release)

	srv, _ := newTestServer(t, nil)
	withStubProvider(t, srv, up.URL)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	c, err := srv.ensureChat("", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b, _ := json.Marshal(map[string]any{"sessionId": c.Session.ID, "prompt": "第一"})
		req := httptest.NewRequest(http.MethodPost, "/api/agent/chat", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
	}()

	// 等它进入 busy
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.isBusy() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !c.isBusy() {
		t.Fatalf("第一个请求没有进入 busy 状态")
	}
	b, _ := json.Marshal(map[string]any{"sessionId": c.Session.ID, "prompt": "第二"})
	req := httptest.NewRequest(http.MethodPost, "/api/agent/chat", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("并发对话应 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
