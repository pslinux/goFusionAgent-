package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
	"fusionagent/internal/keepalive"
)

// 开终端时应自动注入协议、状态文件与环境变量——这是「打开终端就注入」的核心承诺。
func TestBuildTerminalSpecInjectsKeepAlive(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "codex", Agent: "Codex", Model: "gpt-4o"}}
	})

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}

	// 1) 协议全文落地
	promptFile := filepath.Join(root, filepath.FromSlash(keepalive.SubDir), keepalive.PromptName)
	if !strings.Contains(readText(promptFile), "STATE.md") {
		t.Fatalf("协议文件未写入: %s", promptFile)
	}
	// 2) 状态文件骨架落地
	if !strings.Contains(readText(keepaliveStatePath(root)), "## 下一步") {
		t.Fatal("状态文件未创建")
	}
	// 3) codex 的约定文件被注入托管区块
	if !hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("AGENTS.md 未注入托管区块")
	}
	// 4) 环境变量注入，且横幅可读
	env := strings.Join(spec.Env, "\n")
	for _, want := range []string{"FUSION_KEEPALIVE=1", "FUSION_KEEPALIVE_FILE=", "FUSION_KEEPALIVE_STATE="} {
		if !strings.Contains(env, want) {
			t.Errorf("缺少环境变量 %s", want)
		}
	}
	if !strings.Contains(spec.KeepAlive, "会话保持") {
		t.Errorf("横幅摘要缺失: %q", spec.KeepAlive)
	}
	if !strings.Contains(spec.KeepAlive, "新建") {
		t.Errorf("首次注入应显示「新建」: %q", spec.KeepAlive)
	}
}

// 关闭开关后，开终端不得再写入任何托管区块。
func TestBuildTerminalSpecKeepAliveDisabled(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: false}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "codex", Agent: "Codex", Model: "gpt-4o"}}
	})

	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("关闭后不应注入")
	}
	if strings.Contains(spec.KeepAlive, "已注入") {
		t.Errorf("关闭时横幅不应写「已注入」: %q", spec.KeepAlive)
	}
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, "FUSION_KEEPALIVE=1") {
			t.Fatal("关闭后不应注入环境变量")
		}
	}
}

// 关闭开关必须能清理「之前已经注入过」的文件（用户改开关后立刻生效）。
func TestKeepAliveDisabledCleansPreviousInjection(t *testing.T) {
	root := t.TempDir()
	srv, st := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "codex", Agent: "Codex", Model: "gpt-4o"}}
	})
	if _, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "codex")); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if !hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("前置条件不成立：应先注入过")
	}

	cfg := st.Get()
	cfg.KeepAlive.Enabled = false
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.buildTerminalSpec("t2", urlValues("dir", root, "agentId", "codex")); err != nil {
		t.Fatalf("spec#2: %v", err)
	}
	if hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("关闭后应清理已存在的托管区块")
	}
}

// 已有进度时必须判定为「可直接续接」，否则长会话能力只是纸面承诺。
func TestKeepAliveResumedHeader(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true}
		c.Tree = []config.TreeNode{{Path: root, AgentID: "fusion", Agent: "Fusion", Model: "m"}}
	})
	if _, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "fusion")); err != nil {
		t.Fatal(err)
	}
	// 模拟 Agent 写了进度
	if err := os.WriteFile(keepaliveStatePath(root),
		[]byte("# 状态\n\n## 下一步\n\n- 继续实现注入开关的 UI\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, err := srv.buildTerminalSpec("t2", urlValues("dir", root, "agentId", "fusion"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spec.KeepAlive, "续接") {
		t.Fatalf("有进度时横幅应提示可续接: %q", spec.KeepAlive)
	}
	if !strings.Contains(readText(keepaliveStatePath(root)), "继续实现注入开关的 UI") {
		t.Fatal("已有进度被覆盖，续接能力丢失")
	}
}

// 纯 shell 不注入：那里跑的是任意命令，塞提示词没有意义。
func TestKeepAliveSkipsShellAgent(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true}
	})
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", config.ShellAgentID))
	if err != nil {
		t.Fatal(err)
	}
	if spec.KeepAlive != "" {
		t.Fatalf("shell 不应注入: %q", spec.KeepAlive)
	}
	if hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("shell 不应写指令文件")
	}
}

// GET /api/keepalive 必须能给出「开关状态 + 目标文件 + 是否已注入」。
func TestHandleKeepAlivePreview(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true}
		c.DefaultAgentID = "codex"
	})
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	// 注入前
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/keepalive?dir="+urlQueryEscape(root)+"&agentId=codex", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var before map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before["enabled"] != true {
		t.Fatalf("默认应开启: %+v", before)
	}
	if !strings.Contains(before["prompt"].(string), "STATE.md") {
		t.Error("预览应返回协议全文")
	}
	if got := before["injected"].([]any); len(got) != 0 {
		t.Errorf("注入前不应有已注入项: %v", got)
	}

	// POST 立即注入
	body := strings.NewReader(`{"dir":"` + strings.ReplaceAll(root, `\`, `\\`) + `","agentId":"codex"}`)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/keepalive", body)
	req2.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("inject status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var injected map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &injected); err != nil {
		t.Fatal(err)
	}
	if injected["ok"] != true {
		t.Fatalf("注入失败: %+v", injected)
	}
	if !hasKeepAliveBlock(root, "AGENTS.md") {
		t.Fatal("POST 后应写入托管区块")
	}

	// 注入后 GET 应报告已注入
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/keepalive?dir="+urlQueryEscape(root)+"&agentId=codex", nil)
	mux.ServeHTTP(rec3, req3)
	var after map[string]any
	_ = json.Unmarshal(rec3.Body.Bytes(), &after)
	if got := after["injected"].([]any); len(got) == 0 {
		t.Errorf("注入后应报告已注入文件: %+v", after)
	}
}

// keepAlive 段缺省时必须继承：只改网关的保存不能把注入静默关掉。
func TestConfigFullKeepsKeepAliveWhenAbsent(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true, Files: []string{"MY.md"}}
	})
	rec := postConfig(t, srv, `{"gateway":{"mode":"per-agent"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	after := st.Get().KeepAlive
	if !after.Enabled {
		t.Fatal("只改网关时 keepAlive.enabled 被静默关闭")
	}
	if len(after.Files) != 1 || after.Files[0] != "MY.md" {
		t.Fatalf("只改网关时 keepAlive.files 丢失: %v", after.Files)
	}
}

// 保存 keepAlive 段时同样要能只改一半（例如只改 files）。
func TestConfigFullKeepAlivePartial(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.KeepAlive = config.KeepAlive{Enabled: true, Files: []string{"A.md"}}
	})
	if rec := postConfig(t, srv, `{"keepAlive":{"enabled":false}}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	ka := st.Get().KeepAlive
	if ka.Enabled {
		t.Fatal("显式关闭未生效")
	}
	if len(ka.Files) != 1 || ka.Files[0] != "A.md" {
		t.Fatalf("未给出的 files 应保留: %v", ka.Files)
	}
}
