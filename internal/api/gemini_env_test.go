package api

import (
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 面板必须显式覆盖 Gemini 相关环境变量：
// 用户系统里常已配置别家网关（如 GOOGLE_GEMINI_BASE_URL=127.0.0.1:23333），
// 不覆盖会导致面板启动的 Gemini 直连外部、并报 providerId:apiModelId。
func TestGatewayEnvInjectsGeminiVars(t *testing.T) {
	cfg := config.Default()
	cfg.Gateway.Token = "tok"
	agent := config.Agent{ID: "gemini-cli", Name: "Gemini CLI", Model: "deepseek-v4-flash", ProviderID: "google"}

	env := strings.Join(gatewayEnv(cfg, agent, "deepseek-v4-flash"), "\n")

	for _, want := range []string{
		"GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8890",
		"GOOGLE_GENAI_BASE_URL=http://127.0.0.1:8890",
		"GEMINI_API_KEY=tok",
		"GEMINI_MODEL=deepseek-v4-flash",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env missing %q:\n%s", want, env)
		}
	}
	// Base URL 必须不带 /v1（Gemini 走 /v1beta/...）
	if strings.Contains(env, "GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8890/v1") {
		t.Errorf("gemini base url should not carry /v1:\n%s", env)
	}
	// 不应同时设置 GOOGLE_API_KEY，避免 CLI 告警与 Key 冲突
	if strings.Contains(env, "GOOGLE_API_KEY=tok") {
		t.Errorf("GOOGLE_API_KEY should not be set to token:\n%s", env)
	}
	// 关闭注入时不应出现任何 Gemini 变量
	cfg.Gateway.InjectEnv = false
	off := strings.Join(gatewayEnv(cfg, agent, "deepseek-v4-flash"), "\n")
	if strings.Contains(off, "GEMINI") || strings.Contains(off, "GOOGLE_") {
		t.Errorf("injection disabled but gemini env present:\n%s", off)
	}
}

// 当 Agent 绑定的提供方未启用（内置 google 默认关闭）时，
// 模型必须落到实际生效的默认提供方并完成改写，否则横幅与注入模型都是错的。
func TestBuildTerminalSpecFallsBackToEnabledProvider(t *testing.T) {
	root := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		// 只启用 qhbig，内置 google/anthropic 全部关闭（默认状态）
		for i := range c.Gateway.Providers {
			c.Gateway.Providers[i].Enabled = c.Gateway.Providers[i].ID == "qhbig"
		}
		c.Gateway.Providers = append(c.Gateway.Providers, config.Provider{
			ID: "qhbig", Name: "qhbig", BaseURL: "https://x/v1",
			APIKey: "k", Models: []string{"deepseek-v4-flash"},
			Enabled: true, Protocol: "both", AuthStyle: "bearer",
		})
		c.Gateway.Default = "qhbig"
	})

	// gemini-cli 默认绑定 google（已停用），模型为 gemini-2.5-pro
	spec, err := srv.buildTerminalSpec("t1", urlValues("dir", root, "agentId", "gemini-cli"))
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Provider != "qhbig" {
		t.Errorf("provider should fall back to enabled one, got %q", spec.Provider)
	}
	if spec.Model != "deepseek-v4-flash" {
		t.Errorf("model should be mapped to upstream model, got %q", spec.Model)
	}
	env := strings.Join(spec.Env, "\n")
	if !strings.Contains(env, "GEMINI_MODEL=deepseek-v4-flash") {
		t.Errorf("injected gemini model not mapped:\n%s", env)
	}
	if !strings.Contains(env, "FUSION_AGENT_MODEL=deepseek-v4-flash") {
		t.Errorf("fusion agent model not mapped:\n%s", env)
	}
}

// 默认提供方选择：优先 gateway.default，否则取优先级最高的启用项
func TestDefaultEnabledProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Gateway.Providers = []config.Provider{
		{ID: "a", BaseURL: "https://a", Enabled: false, Priority: 1},
		{ID: "b", BaseURL: "https://b", Enabled: true, Priority: 5},
		{ID: "c", BaseURL: "https://c", Enabled: true, Priority: 2},
	}
	cfg.Gateway.Default = ""
	p, err := defaultEnabledProvider(cfg)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if p.ID != "c" {
		t.Errorf("expected highest priority enabled provider c, got %q", p.ID)
	}

	cfg.Gateway.Default = "b"
	p, err = defaultEnabledProvider(cfg)
	if err != nil || p.ID != "b" {
		t.Errorf("expected explicit default b, got %q err=%v", p.ID, err)
	}

	// 全部停用时报错
	for i := range cfg.Gateway.Providers {
		cfg.Gateway.Providers[i].Enabled = false
	}
	if _, err := defaultEnabledProvider(cfg); err == nil {
		t.Error("expected error when no provider enabled")
	}
}
