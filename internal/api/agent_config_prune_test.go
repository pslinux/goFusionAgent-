package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// TestPruneJSONPath 锁定「删除废弃键」的基础行为。
func TestPruneJSONPath(t *testing.T) {
	obj := map[string]interface{}{
		"plugins": map[string]interface{}{
			"entries":  map[string]interface{}{},
			"installs": map[string]interface{}{"x": 1},
		},
		"models": map[string]interface{}{"providers": map[string]interface{}{}},
	}
	pruneJSONPath(obj, "plugins.installs")
	plugins, _ := obj["plugins"].(map[string]interface{})
	if _, ok := plugins["installs"]; ok {
		t.Fatalf("plugins.installs 应被删除：%+v", plugins)
	}
	if _, ok := plugins["entries"]; !ok {
		t.Fatalf("其它键不应受影响：%+v", plugins)
	}
	// 不存在的路径不应 panic / 不应误删
	pruneJSONPath(obj, "a.b.c")
	pruneJSONPath(obj, "models.nope.x")
	if _, ok := obj["models"]; !ok {
		t.Fatalf("不存在的路径不应删除任何东西：%+v", obj)
	}
}

// TestOpenClawPlanPrunesRetiredKey 锁定 openclaw 的关键修复：
// plugins.installs 是 openclaw 2026.11.x 的 retired key，存在就会让整份配置
// 被判为 unavailable（于是完全忽略面板写的 provider）。
func TestOpenClawPlanPrunesRetiredKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	cfg := config.Default()
	cfg.Gateway.LocalURL = "http://127.0.0.1:8890"
	cfg.Gateway.Token = "tok"
	a := config.Agent{ID: "openclaw", Name: "OpenClaw", Command: "openclaw", Builtin: true}

	plan := buildAgentConfigPlan(cfg, a)
	if plan.Manual {
		t.Fatalf("openclaw 应可自动写入，实际 manual=true")
	}
	found := false
	for _, p := range plan.Prune {
		if p == "plugins.installs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("openclaw 的 plan 必须声明清理 plugins.installs，实际 %v", plan.Prune)
	}

	// 造一个带废弃键的旧配置，写入后应被清掉，且 provider 正确
	dir := filepath.Join(home, ".openclaw")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "openclaw.json")
	old := `{
	  "agents": {"defaults": {"model": {"primary": "old/model"}}, "entries": {}},
	  "plugins": {"installs": {"a": 1}, "entries": {}},
	  "models": {"providers": {"old": {"baseUrl": "http://other"}}},
	  "wizard": {"lastRunMode": "local"}
	}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAgentConfig(plan); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("写出的 JSON 无效: %v", err)
	}
	plugins, _ := got["plugins"].(map[string]interface{})
	if _, ok := plugins["installs"]; ok {
		t.Fatalf("废弃键 plugins.installs 应被清理：%s", string(b))
	}
	if _, ok := plugins["entries"]; !ok {
		t.Fatalf("plugins.entries 应保留：%s", string(b))
	}
	// 用户其它配置保留
	if _, ok := got["wizard"]; !ok {
		t.Fatalf("wizard 段应保留：%s", string(b))
	}
	models, _ := got["models"].(map[string]interface{})
	provs, _ := models["providers"].(map[string]interface{})
	if _, ok := provs["old"]; !ok {
		t.Fatalf("用户旧 provider 应保留（不删别家配置）：%s", string(b))
	}
	fusion, ok := provs["fusion"].(map[string]interface{})
	if !ok {
		t.Fatalf("应写入 fusion provider：%s", string(b))
	}
	if !strings.Contains(fusion["baseUrl"].(string), "127.0.0.1:8890") {
		t.Fatalf("fusion.baseUrl 应指向面板：%v", fusion["baseUrl"])
	}
	agents, _ := got["agents"].(map[string]interface{})
	defs, _ := agents["defaults"].(map[string]interface{})
	m, _ := defs["model"].(map[string]interface{})
	if !strings.HasPrefix(m["primary"].(string), "fusion/") {
		t.Fatalf("默认模型应指向 fusion：%v", m["primary"])
	}
	// .bak 必须存在（可回滚）
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("应留下 .bak 备份: %v", err)
	}
}
