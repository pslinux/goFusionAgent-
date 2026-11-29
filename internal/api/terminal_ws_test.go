package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fusionagent/internal/agents"
	"fusionagent/internal/config"
	"fusionagent/internal/gateway"
	"fusionagent/internal/store"
	"fusionagent/internal/terminal"
)

// echoAgent 返回一个跨平台的“打印后退出”的 Agent 配置
func echoAgent() config.Agent {
	if runtime.GOOS == "windows" {
		return config.Agent{ID: "echo-test", Name: "Echo Test", Command: "cmd.exe", Args: "/c echo ws-hello", Model: "gpt-4o", ProviderID: "openai"}
	}
	return config.Agent{ID: "echo-test", Name: "Echo Test", Command: "/bin/sh", Args: `-c "echo ws-hello"`, Model: "gpt-4o", ProviderID: "openai"}
}

func startWSTestServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.New(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	cfg := st.Get()
	cfg.Agents = append([]config.Agent{echoAgent()}, cfg.Agents...)
	cfg.Gateway.InjectEnv = false
	// 本文件测的是 PTY 传输本身（回放/重连/resize/关闭），不是提示词注入。
	// 关掉会话保持，避免测试在 t.TempDir() 里写 .fusion/ 与 AGENTS.md——
	// Windows 上 shell 进程尚未完全退出时，临时目录清理会因「非空」偶发失败，
	// 那是清理时序问题，不是终端功能问题。注入行为由 keepalive_test.go 专门覆盖。
	cfg.KeepAlive.Enabled = false
	if err := st.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	cfg = st.Get()
	terms := terminal.NewManager(cfg.Shell)
	t.Cleanup(terms.CloseAll)
	srv := New(st, agents.New(cfg), gateway.New(cfg), terms, nil)

	mux := http.NewServeMux()
	srv.Routes(mux, "")
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, st
}

func wsURL(ts *httptest.Server, id, dir string) string {
	u := strings.Replace(ts.URL, "http://", "ws://", 1)
	return u + "/api/terminal/" + id + "?dir=" + dir + "&agentId=echo-test&cols=100&rows=30"
}

func TestTerminalWebSocketRunsAgent(t *testing.T) {
	ts, _ := startWSTestServer(t)
	dir := t.TempDir()

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(ts, "ws1", dir), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	var out strings.Builder
	exited := false
	for !exited {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v (output=%q)", err, out.String())
		}
		var msg terminal.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "output":
			out.WriteString(msg.Data)
		case "banner":
			if !strings.Contains(msg.Data, "Agent: Echo Test") {
				t.Fatalf("banner missing agent: %q", msg.Data)
			}
		case "status":
			if msg.Data == "exited" {
				exited = true
			}
		}
	}
	if !strings.Contains(out.String(), "ws-hello") {
		t.Fatalf("agent output missing: %q", out.String())
	}

	// 会话在 WS 断开后仍保留，重连应回放历史
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL(ts, "ws1", dir), nil)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	defer conn2.Close()
	_ = conn2.SetReadDeadline(time.Now().Add(10 * time.Second))

	replay := strings.Builder{}
	for i := 0; i < 3; i++ {
		_, raw, err := conn2.ReadMessage()
		if err != nil {
			t.Fatalf("reconnect read: %v", err)
		}
		var msg terminal.Message
		if json.Unmarshal(raw, &msg) == nil && msg.Type == "output" {
			replay.WriteString(msg.Data)
			break
		}
	}
	if !strings.Contains(replay.String(), "ws-hello") {
		t.Fatalf("replay missing history: %q", replay.String())
	}

	// HTTP DELETE 关闭会话
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/terminal/ws1", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
}

func TestTerminalWebSocketInvalidDir(t *testing.T) {
	ts, _ := startWSTestServer(t)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(ts, "bad", filepath.Join(os.TempDir(), "fusion-not-exist-xyz")), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var msg terminal.Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if msg.Type != "error" || !strings.Contains(msg.Data, "目录不存在") {
		t.Fatalf("expected dir error, got %+v", msg)
	}
}

func TestTerminalResizeMessage(t *testing.T) {
	ts, _ := startWSTestServer(t)
	dir := t.TempDir()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(ts, "rz", dir), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(map[string]interface{}{"type": "resize", "cols": 90, "rows": 20}); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	if err := conn.WriteJSON(map[string]interface{}{"type": "input", "data": ""}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	// 不崩溃即通过；再发 close 让服务端回收
	_ = conn.WriteJSON(map[string]interface{}{"type": "close"})
}
