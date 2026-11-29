package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 覆盖 TOML 合并：只改我们声明的顶层键与小节，用户其它内容必须原样保留。
func TestMergeTOMTPreservesUserContent(t *testing.T) {
	existing := `model = "gpt-5"
approval_policy = "never"

[model_providers.cherry-gateway]
name = "OpenAI"
base_url = "http://127.0.0.1:23333/v1"

[model_providers.fusion]
name = "old"
base_url = "http://old/v1"

[projects."d:\\coding\\x"]
trust_level = "trusted"

[plugins."a@b"]
enabled = true
`
	snippet := `model = "deepseek-v4-flash"
model_provider = "fusion"

[model_providers.fusion]
name = "FusionAgent Gateway"
base_url = "http://127.0.0.1:8890/v1"
wire_api = "responses"
env_key = "OPENAI_API_KEY"
`
	out := mergeTOML(existing, snippet)

	for _, want := range []string{
		`model = "deepseek-v4-flash"`,
		`model_provider = "fusion"`,
		`approval_policy = "never"`,
		"http://127.0.0.1:23333/v1",
		`trust_level = "trusted"`,
		`[plugins."a@b"]`,
		`wire_api = "responses"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("合并结果缺少 %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "http://old/v1") {
		t.Errorf("旧 fusion provider 未被替换\n---\n%s", out)
	}
	if strings.Count(out, `model = "deepseek-v4-flash"`) != 1 {
		t.Errorf("model 顶层键出现多次\n---\n%s", out)
	}
	// 顶层键必须都在第一个 [section] 之前
	firstSection := strings.Index(out, "\n[")
	head := out
	if firstSection >= 0 {
		head = out[:firstSection]
	}
	if !strings.Contains(head, "model_provider") {
		t.Errorf("顶层键跑到表后面了\n---\n%s", out)
	}
}

// 空文件/不存在文件时直接写 snippet。
func TestMergeTOMLOnEmpty(t *testing.T) {
	out := mergeTOML("", "model = \"m\"\n\n[model_providers.fusion]\nbase_url = \"u\"\n")
	if !strings.Contains(out, `model = "m"`) || !strings.Contains(out, "[model_providers.fusion]") {
		t.Fatalf("空文件合并异常: %s", out)
	}
}

// 跨行数组不得被当成续行吞掉用户后续键。
func TestMergeTOMLKeepsMultilineArray(t *testing.T) {
	existing := "arr = [\n  \"a\",\n  \"b\",\n]\nkeep = 1\n\n[model_providers.fusion]\nname = \"x\"\n"
	out := mergeTOML(existing, "model = \"m\"\n\n[model_providers.fusion]\nname = \"fusion\"\n")
	if !strings.Contains(out, `keep = 1`) {
		t.Fatalf("跨行数组后用户键丢失: %s", out)
	}
	if !strings.Contains(out, `"a"`) || !strings.Contains(out, `"b"`) {
		t.Fatalf("跨行数组被破坏: %s", out)
	}
}

// JSON 深合并：嵌套对象递归合并，其它键保留。
func TestDeepMergeJSON(t *testing.T) {
	existing := map[string]interface{}{
		"env":         map[string]interface{}{"KEEP": "1", "ANTHROPIC_BASE_URL": "http://old"},
		"permissions": map[string]interface{}{"allow": []interface{}{"Bash(git:*)"}},
		"theme":       "dark",
	}
	incoming := map[string]interface{}{
		"env": map[string]interface{}{"ANTHROPIC_BASE_URL": "http://new", "NEW": "2"},
	}
	deepMerge(existing, incoming)

	env := existing["env"].(map[string]interface{})
	if env["KEEP"] != "1" {
		t.Errorf("env 旧键丢失: %+v", env)
	}
	if env["ANTHROPIC_BASE_URL"] != "http://new" {
		t.Errorf("env 未覆盖: %+v", env)
	}
	if env["NEW"] != "2" {
		t.Errorf("env 新键未写入: %+v", env)
	}
	if existing["theme"] != "dark" {
		t.Errorf("无关键丢失")
	}
	if _, ok := existing["permissions"]; !ok {
		t.Errorf("permissions 丢失")
	}
}

// 写 JSON 全流程：已有文件被保留 + 生成 .bak。
func TestWriteAgentConfigJSONMergesAndBacksUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	orig := `{"permissions":{"allow":["Bash(git:*)"]},"env":{"OLD":"1"}}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := AgentConfigPlan{
		Kind:    "json",
		Path:    path,
		Snippet: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:8890"},"includeCoAuthoredBy":false}`,
	}
	if err := writeAgentConfig(plan); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	bak, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("未生成 .bak: %v", err)
	}
	if string(bak) != orig {
		t.Errorf(".bak 内容不是原文")
	}
	raw, _ := os.ReadFile(path)
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("写入结果不是合法 JSON: %v\n%s", err, raw)
	}
	if _, ok := got["permissions"]; !ok {
		t.Errorf("permissions 被丢弃: %s", raw)
	}
	if got["includeCoAuthoredBy"] != false {
		t.Errorf("新键未写入: %s", raw)
	}
	env := got["env"].(map[string]interface{})
	if env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:8890" {
		t.Errorf("env 未覆盖: %+v", env)
	}
}

// 写 TOML 全流程：用户小节保留。
func TestWriteAgentConfigTOMLMerges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("model = \"old\"\n\n[desktop]\ntheme = \"dark\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := AgentConfigPlan{
		Kind:    "toml",
		Path:    path,
		Snippet: "model = \"new\"\n\n[model_providers.fusion]\nbase_url = \"http://127.0.0.1:8890/v1\"\n",
	}
	if err := writeAgentConfig(plan); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	raw, _ := os.ReadFile(path)
	s := string(raw)
	if !strings.Contains(s, `model = "new"`) {
		t.Errorf("model 未更新: %s", s)
	}
	if !strings.Contains(s, "[desktop]") || !strings.Contains(s, `theme = "dark"`) {
		t.Errorf("desktop 小节丢失: %s", s)
	}
	if !strings.Contains(s, "[model_providers.fusion]") {
		t.Errorf("provider 未写入: %s", s)
	}
}

// 每个内置 Agent 都要给出可用的配置方案。
func TestBuildAgentConfigPlanCoversAllAgents(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.LocalURL = "http://127.0.0.1:8890"
	cfg.Gateway.Token = "tok"
	ids := []string{"claude-code", "codex", "gemini-cli", "opencode", "pi", "kimi-code", "dsh", "hermes", "openclaw"}
	for _, id := range ids {
		plan := buildAgentConfigPlan(cfg, config.Agent{ID: id, Name: id, Model: "deepseek-v4-flash"})
		if plan.Kind == "" {
			t.Errorf("%s: kind 为空", id)
		}
		if !strings.Contains(plan.Snippet, "8890") && !strings.Contains(plan.Snippet, "tok") {
			t.Errorf("%s: snippet 未指向网关\n%s", id, plan.Snippet)
		}
		if !plan.Manual && plan.Path == "" {
			t.Errorf("%s: 非手动模式却没有路径", id)
		}
	}
}

// TestOpenclawConfigIsAutoWritable 锁定 openclaw 必须能自动写入。
// 回归背景：openclaw 曾被标成 Manual=true，只生成「片段指引」。
// 用户点「修复」后界面显示成功，但 openclaw.json 仍指向别家网关，
// Agent 依然起不来（实测报 405 / 要求登录）。既然面板已有 JSON 深合并能力，
// 就不应该退化成「让用户自己改」。
func TestOpenclawConfigIsAutoWritable(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.LocalURL = "http://127.0.0.1:8890"
	cfg.Gateway.Token = "tok"
	plan := buildAgentConfigPlan(cfg, config.Agent{ID: "openclaw", Name: "OpenClaw", Model: "deepseek-v4-flash"})

	if plan.Manual {
		t.Fatalf("openclaw 不应是 manual：面板具备 JSON 深合并，应自动写入")
	}
	if plan.Kind != "json" {
		t.Fatalf("openclaw kind 应为 json，实际 %q", plan.Kind)
	}
	if plan.Path == "" || !strings.HasSuffix(plan.Path, "openclaw.json") {
		t.Fatalf("openclaw 路径异常：%q", plan.Path)
	}
	// 片段必须是**合法 JSON**，否则 writeAgentConfig 的 json 分支会直接报错
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(plan.Snippet), &parsed); err != nil {
		t.Fatalf("片段不是合法 JSON：%v\n%s", err, plan.Snippet)
	}
	// 关键路径必须存在：models.providers.fusion.baseUrl 与 agents.defaults.model.primary
	var ok bool
	if _, ok = parsed["models"].(map[string]interface{}); !ok {
		t.Fatalf("缺少 models 段\n%s", plan.Snippet)
	}
	if !strings.Contains(plan.Snippet, "127.0.0.1:8890/v1") {
		t.Fatalf("baseUrl 未指向本面板网关\n%s", plan.Snippet)
	}
	if !strings.Contains(plan.Snippet, "fusion/deepseek-v4-flash") {
		t.Fatalf("默认模型未指向 fusion/<model>\n%s", plan.Snippet)
	}
	// models[0].name 是 openclaw 的必填字段：缺了它 openclaw 会拒绝启动，
	// 表现为「面板说修好了、Agent 却报 config is invalid」（真实踩过）。
	if !strings.Contains(plan.Snippet, `"name": "deepseek-v4-flash"`) {
		t.Fatalf("models[0] 缺少必填的 name 字段\n%s", plan.Snippet)
	}
}
