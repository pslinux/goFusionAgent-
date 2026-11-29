package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 配置指向别家网关必须被识别（这是「一直要求登录」的头号根因）。
func TestConfigPointsElsewhere(t *testing.T) {
	dir := t.TempDir()
	local := "http://127.0.0.1:8890"

	mk := func(name, content string) AgentConfigPlan {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return AgentConfigPlan{Path: p, Kind: "json"}
	}

	cases := []struct {
		name    string
		content string
		wantHit bool
	}{
		{
			name:    "指向别家网关",
			content: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:23333"}}`,
			wantHit: true,
		},
		{
			name:    "指向本面板（带尾斜杠）",
			content: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:8890/"}}`,
			wantHit: false,
		},
		{
			name:    "TOML base_url 指向别处",
			content: "[model_providers.fusion]\nbase_url = \"http://127.0.0.1:15721/v1\"\n",
			wantHit: true,
		},
		{
			name:    "TOML 指向本面板",
			content: "[model_providers.fusion]\nbase_url = \"http://127.0.0.1:8890/v1\"\n",
			wantHit: false,
		},
		{
			name:    "env 文件指向别处",
			content: "GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:23333\n",
			wantHit: true,
		},
		{
			name:    "没有任何 base_url",
			content: `{"permissions":{"allow":["Bash"]}}`,
			wantHit: false,
		},
		{
			name:    "整行注释里的地址不算",
			content: "# base_url = http://127.0.0.1:23333\nMODEL=x\n",
			wantHit: false,
		},
		{
			name:    "行内注释里的地址不算",
			content: "MODEL=x # base_url = http://127.0.0.1:23333\n",
			wantHit: false,
		},
	}
	for i, c := range cases {
		plan := mk(c.name+string(rune('a'+i))+".json", c.content)
		got := configPointsElsewhere(plan, local)
		if c.wantHit && got == "" {
			t.Errorf("%s：应报错但通过\n%s", c.name, c.content)
		}
		if !c.wantHit && got != "" {
			t.Errorf("%s：不应报错但报了 %q", c.name, got)
		}
	}
}

func TestExtractURLs(t *testing.T) {
	got := extractURLs(`base_url = "http://127.0.0.1:8890/v1"`)
	if len(got) != 1 || got[0] != "http://127.0.0.1:8890/v1" {
		t.Errorf("提取失败: %#v", got)
	}
	got = extractURLs(`a=https://x.y/z, b=http://q:1/`)
	if len(got) != 2 {
		t.Errorf("应提取 2 个: %#v", got)
	}
	if got := extractURLs("no url here"); len(got) != 0 {
		t.Errorf("无 URL 时不应有结果: %#v", got)
	}
}

func TestNormalizeURL(t *testing.T) {
	if normalizeURL("HTTP://127.0.0.1:8890/") != "127.0.0.1:8890" {
		t.Errorf("归一化失败: %q", normalizeURL("HTTP://127.0.0.1:8890/"))
	}
	if normalizeURL("https://a.b/v1") != "a.b/v1" {
		t.Errorf("归一化失败: %q", normalizeURL("https://a.b/v1"))
	}
}

// 诊断必须把「指向别家网关的配置」判为 fail，并能修。
// 做法：把 HOME 指到临时目录，使 claude 配置解析到我们的临时文件。
func TestDiagDetectsWrongGateway(t *testing.T) {
	dir := t.TempDir()
	claudeDir := filepath.Join(dir, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(claudeDir, "settings.json")
	_ = os.WriteFile(cfgPath, []byte(`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:23333"}}`), 0o600)

	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	srv, _ := newTestServer(t, nil)
	rep := srv.diagAgent(config.Agent{
		ID: "claude-code", Name: "Claude Code", Command: "claude",
		Model: "deepseek-v4-flash", ProviderID: "qhbig",
	}, false)

	found := false
	for _, it := range rep.Items {
		if it.Key == "config" && it.Status == "fail" && strings.Contains(it.Detail, "23333") {
			found = true
			if !it.Fixable {
				t.Errorf("应标记为可修复")
			}
		}
	}
	if !found {
		t.Fatalf("未识别出指向 23333 的配置: %+v", rep.Items)
	}
}
