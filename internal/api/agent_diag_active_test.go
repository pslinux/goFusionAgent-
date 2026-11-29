package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 回归背景：openclaw.json 里常并存多个 provider。用户切到 fusion 之后，
// 旧的 cherry-xxx（指向别家网关）仍留在文件里。原实现逐个 baseUrl 比对，
// 于是「修复成功了但诊断一直 broken」——用户会认为修复功能坏了。
// 正确行为：只看**当前生效**的 provider（由 agents.defaults.model.primary 决定）。
func TestConfigPointsElsewhereUsesActiveProviderOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "openclaw.json")
	body := `{
  "models": {
    "providers": {
      "cherry-old": {
        "baseUrl": "https://upstream.example.com/v1",
        "apiKey": "x",
        "api": "openai-completions",
        "models": [{ "id": "qwen3-next-80b-a3b-thinking" }]
      },
      "fusion": {
        "baseUrl": "http://127.0.0.1:8890/v1",
        "apiKey": "fusion-local",
        "api": "openai-completions",
        "models": [{ "id": "deepseek-v4-flash" }]
      }
    }
  },
  "agents": {
    "defaults": {
      "model": { "primary": "fusion/deepseek-v4-flash" }
    }
  }
}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := AgentConfigPlan{Kind: "json", Path: p}
	if got := configPointsElsewhere(plan, "http://127.0.0.1:8890"); got != "" {
		t.Fatalf("生效 provider 已指向本面板，不应报错；实际：%s", got)
	}

	// 反过来：把 primary 切到旧 provider，就必须报错
	body2 := strings.Replace(body, `"primary": "fusion/deepseek-v4-flash"`,
		`"primary": "cherry-old/qwen3-next-80b-a3b-thinking"`, 1)
	if err := os.WriteFile(p, []byte(body2), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configPointsElsewhere(plan, "http://127.0.0.1:8890"); got == "" {
		t.Fatal("生效 provider 指向别家网关，必须报错")
	}
}

// 只有一个 provider 且没有 primary 时，该 provider 就是生效的。
func TestConfigPointsElsewhereSingleProvider(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "single.json")
	if err := os.WriteFile(p, []byte(`{
  "models": { "providers": { "only": { "baseUrl": "https://api.example.com/v1" } } }
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := AgentConfigPlan{Kind: "json", Path: p}
	if got := configPointsElsewhere(plan, "http://127.0.0.1:8890"); got == "" {
		t.Fatal("唯一 provider 指向别家网关，必须报错")
	}
}
