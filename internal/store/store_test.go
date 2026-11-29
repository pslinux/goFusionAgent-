package store

import (
	"path/filepath"
	"testing"

	"fusionagent/internal/config"
)

func TestNewCreatesDefaultConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cfg := st.Get()
	if cfg == nil || cfg.Listen == "" {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
	// 断言内置 Agent 数量 == Default() 里的条目数（不写死数字）。
	// 写死 13 时，每新增一个内置 Agent 都要改测试；改为以 Default() 为准，
	// 这样「新增内置 Agent」本身不会造成假红（见 decisions D-115）。
	want := len(config.Default().Agents)
	if len(cfg.Agents) != want {
		t.Fatalf("expected %d builtin agents, got %d", want, len(cfg.Agents))
	}
	if cfg.DefaultAgentID != "fusion" {
		t.Fatalf("默认 Agent 应为 fusion，实际 %q", cfg.DefaultAgentID)
	}
	if cfg.Gateway.LocalURL == "" || len(cfg.Gateway.Providers) == 0 {
		t.Fatalf("gateway defaults missing: %+v", cfg.Gateway)
	}
}

func TestSetKeepsPointerIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// 模拟 agents/gateway 服务初始化时持有的指针
	held := st.Get()

	next := config.Default()
	next.Listen = ":9999"
	next.Gateway.Mode = "per-agent"
	if err := st.Set(next); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if held.Listen != ":9999" || held.Gateway.Mode != "per-agent" {
		t.Fatalf("held pointer not updated: %+v", held)
	}
	if st.Get() != held {
		t.Fatal("config pointer replaced; services would read stale config")
	}
}

func TestSetPersistsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cfg := st.Get()
	cfg.Shell = "/custom/sh"
	if err := st.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	st2, err := New(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st2.Get().Shell != "/custom/sh" {
		t.Fatalf("shell not persisted: %q", st2.Get().Shell)
	}
}

func TestSetRejectsNil(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := st.Set(nil); err == nil {
		t.Fatal("expected error for nil config")
	}
}

func TestNormalizeFillsLegacyFields(t *testing.T) {
	cfg := &config.Config{
		Gateway: config.Gateway{
			Providers: []config.Provider{{ID: "p1", BaseURL: "https://x", Enabled: true}},
		},
	}
	cfg.Normalize()
	if cfg.Gateway.Mode != "unified" {
		t.Fatalf("mode = %q", cfg.Gateway.Mode)
	}
	if cfg.Gateway.Default != "p1" {
		t.Fatalf("default = %q", cfg.Gateway.Default)
	}
	if cfg.Gateway.Providers[0].Protocol != "openai" {
		t.Fatalf("protocol = %q", cfg.Gateway.Providers[0].Protocol)
	}
	if cfg.Gateway.LocalURL == "" {
		t.Fatal("localUrl not filled")
	}
}

func TestNormalizeMigratesLegacyListen(t *testing.T) {
	cfg := &config.Config{Listen: ":8890"}
	cfg.Normalize()
	if cfg.Listen != "127.0.0.1:8890" {
		t.Fatalf("legacy listen not migrated: %q", cfg.Listen)
	}
	cfg2 := &config.Config{Listen: "0.0.0.0:9000"}
	cfg2.Normalize()
	if cfg2.Listen != "0.0.0.0:9000" {
		t.Fatalf("explicit listen should be kept: %q", cfg2.Listen)
	}
}

// 老配置里内置 Agent 的 Args 是空串（会直接启动失败），
// Normalize 必须补齐，否则升级后「配置没变但还是起不来」。
func TestNormalizeMigratesBuiltinAgentArgs(t *testing.T) {
	legacy := []config.Agent{
		{ID: "hermes", Name: "Hermes", Command: "hermes", Builtin: true},
		{ID: "dsh", Name: "DeepSeek Harness", Command: "dsh", Builtin: true},
		{ID: "codex", Name: "Codex", Command: "codex", Builtin: true},
		{ID: "custom", Name: "Custom", Command: "x", Builtin: false},
	}
	cfg := &config.Config{Agents: legacy}
	cfg.Normalize()

	got := map[string]string{}
	for _, a := range cfg.Agents {
		got[a.ID] = a.Args
	}
	if got["hermes"] != "--tui" {
		t.Errorf("hermes args = %q", got["hermes"])
	}
	if got["dsh"] != "--profile web --no-open --port 0" {
		t.Errorf("dsh args = %q", got["dsh"])
	}
	if got["codex"] != "" {
		t.Errorf("codex should be untouched, got %q", got["codex"])
	}
	if got["custom"] != "" {
		t.Errorf("custom agent should be untouched, got %q", got["custom"])
	}
	if cfg.Version != config.CurrentVersion {
		t.Errorf("version = %d", cfg.Version)
	}
}

// 用户手工填过的参数不能被迁移覆盖
func TestNormalizeKeepsUserAgentArgs(t *testing.T) {
	cfg := &config.Config{Agents: []config.Agent{
		{ID: "hermes", Command: "hermes", Args: "--chat", Builtin: true},
		{ID: "dsh", Command: "dsh", Args: "--profile desktop", Builtin: true},
	}}
	cfg.Normalize()
	// Normalize 会把内置 fusion 补到列表首位，因此按 ID 查找而不是用下标
	if args := agentArgs(cfg, "hermes"); args != "--chat" {
		t.Fatalf("user args overwritten: %q", args)
	}
	if args := agentArgs(cfg, "dsh"); args != "--profile desktop" {
		t.Fatalf("user dsh args overwritten: %q", args)
	}
	// 必须自动补上 fusion，否则默认 Agent 悬空
	if !hasAgent(cfg, "fusion") {
		t.Fatal("Normalize 未补内置 fusion Agent")
	}
}

// v2 写入的 --profile headless 会立即退出，必须允许升级覆盖
func TestNormalizeReplacesBrokenDSHArgs(t *testing.T) {
	cfg := &config.Config{Agents: []config.Agent{
		{ID: "dsh", Command: "dsh", Args: "--profile headless", Builtin: true},
	}}
	cfg.Normalize()
	if args := agentArgs(cfg, "dsh"); args != "--profile web --no-open --port 0" {
		t.Fatalf("broken dsh args not migrated: %q", args)
	}
}

// agentArgs 按 ID 取某个 Agent 的启动参数。
func agentArgs(cfg *config.Config, id string) string {
	for _, a := range cfg.Agents {
		if a.ID == id {
			return a.Args
		}
	}
	return ""
}

// hasAgent 判断配置里是否存在该 Agent。
func hasAgent(cfg *config.Config, id string) bool {
	for _, a := range cfg.Agents {
		if a.ID == id {
			return true
		}
	}
	return false
}
