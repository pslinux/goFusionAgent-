package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 回归背景：Hermes 的 config.yaml 曾被标为 Manual，面板从不写它，
// 于是 base_url 一直指向别家网关，Hermes 的请求完全绕过面板（网关命中 0），
// 而诊断因为 YAML 没有校验分支而显示 ok。这里锁定：
//  1. YAML 合并只替换 model 段，保留 display / onboarding
//  2. hermes 必须可自动写入
func TestMergeYAMLTopLevelKeepsOtherSections(t *testing.T) {
	existing := `model:
  provider: openai
  default: gpt-4o
  base_url: https://old.example.com/v1
  api_key: sk-old
  api_mode: chat_completions
display:
  skin: ares
  language: cn
onboarding:
  seen:
    openclaw_residue_cleanup: true
`
	snippet := `model:
  provider: custom
  default: deepseek-v4-flash
  base_url: http://127.0.0.1:8890/v1
  api_key: fusion-local
  api_mode: chat_completions`

	out := mergeYAMLTopLevel(existing, snippet)

	// model 段被替换
	if !strings.Contains(out, "http://127.0.0.1:8890/v1") {
		t.Fatalf("base_url 未替换\n%s", out)
	}
	if strings.Contains(out, "https://old.example.com") {
		t.Fatalf("旧的 base_url 仍在\n%s", out)
	}
	// 其它段必须原样保留
	for _, keep := range []string{"display:", "skin: ares", "language: cn", "onboarding:", "openclaw_residue_cleanup: true"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("丢失了 %q\n%s", keep, out)
		}
	}
	// 不能出现重复的 model 段
	if strings.Count(out, "model:") != 1 {
		t.Fatalf("model 段重复\n%s", out)
	}
}

func TestMergeYAMLTopLevelOnEmpty(t *testing.T) {
	snippet := "model:\n  provider: custom\n"
	out := mergeYAMLTopLevel("", snippet)
	if !strings.Contains(out, "provider: custom") {
		t.Fatalf("空文件应直接写入 snippet，实际 %q", out)
	}
}

// hermes 必须可自动写入（不再 manual），且片段是合法 YAML 结构。
func TestHermesConfigIsAutoWritable(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.LocalURL = "http://127.0.0.1:8890"
	cfg.Gateway.Token = "fusion-local"
	plan := buildAgentConfigPlan(cfg, config.Agent{ID: "hermes", Name: "Hermes", Model: "deepseek-v4-flash"})
	if plan.Manual {
		t.Fatal("hermes 不应是 manual：面板应能只替换 model 段")
	}
	if plan.Kind != "yaml" {
		t.Fatalf("hermes kind 应为 yaml，实际 %q", plan.Kind)
	}
	if !strings.HasSuffix(plan.Path, filepath.Join("hermes", "config.yaml")) {
		t.Fatalf("hermes 路径异常：%q", plan.Path)
	}
	for _, want := range []string{"model:", "provider: custom", "base_url: http://127.0.0.1:8890/v1", "api_mode: chat_completions"} {
		if !strings.Contains(plan.Snippet, want) {
			t.Fatalf("片段缺少 %q\n%s", want, plan.Snippet)
		}
	}
}

// YAML 校验必须能发现结构问题（此前 YAML 无校验，任何内容都判合法）。
func TestValidateConfigFileYAML(t *testing.T) {
	dir := t.TempDir()

	// 正常
	good := filepath.Join(dir, "good.yaml")
	os.WriteFile(good, []byte("model:\n  base_url: http://127.0.0.1:8890/v1\n"), 0o600)
	if got := validateConfigFile(AgentConfigPlan{Kind: "yaml", Path: good}); got != "" {
		t.Fatalf("正常 YAML 不应报错，实际：%s", got)
	}

	// 顶层行缺冒号
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("model\n  base_url: x\n"), 0o600)
	if got := validateConfigFile(AgentConfigPlan{Kind: "yaml", Path: bad}); got == "" {
		t.Fatal("顶层行缺冒号必须报错")
	}

	// 制表符缩进
	tab := filepath.Join(dir, "tab.yaml")
	os.WriteFile(tab, []byte("model:\n\tbase_url: x\n"), 0o600)
	if got := validateConfigFile(AgentConfigPlan{Kind: "yaml", Path: tab}); got == "" {
		t.Fatal("制表符缩进必须报错")
	}
}

// YAML 里指向别家网关必须被 configPointsElsewhere 发现。
func TestConfigPointsElsewhereYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	os.WriteFile(p, []byte(`model:
  provider: custom
  default: deepseek-v4-flash
  base_url: https://upstream.example.com/v1
`), 0o600)
	plan := AgentConfigPlan{Kind: "yaml", Path: p}
	if got := configPointsElsewhere(plan, "http://127.0.0.1:8890"); got == "" {
		t.Fatal("YAML 指向别家网关必须报错")
	}

	// 指向本面板则不报
	os.WriteFile(p, []byte("model:\n  base_url: http://127.0.0.1:8890/v1\n"), 0o600)
	if got := configPointsElsewhere(plan, "http://127.0.0.1:8890"); got != "" {
		t.Fatalf("指向本面板不应报错，实际：%s", got)
	}
}
