package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"fusionagent/internal/config"
)

// 保存必须留 .bak —— README 承诺「写配置前一律备份」。
//
// 以前直接 os.WriteFile 覆盖：用户把配置改坏一次就再也回不去了。
func TestSaveCreatesBak(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	st, err := New(p)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	// 第一次保存（创建）
	if err := st.Save(); err != nil {
		t.Fatalf("save#1: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("主文件应存在: %v", err)
	}

	// 改一个字段再保存：此时应产生 .bak（内容是上一版）
	cfg := st.Get()
	cfg.Listen = "127.0.0.1:9999"
	if err := st.Save(); err != nil {
		t.Fatalf("save#2: %v", err)
	}
	bak := p + ".bak"
	b, err := os.ReadFile(bak)
	if err != nil {
		t.Fatalf(".bak 未生成: %v", err)
	}
	var old config.Config
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatalf(".bak 不是合法 JSON（无法用于回滚）: %v", err)
	}
	if old.Listen == "127.0.0.1:9999" {
		t.Error(".bak 应该是「修改前」的内容，不能是最新内容")
	}

	// 主文件必须是新值
	var cur config.Config
	raw, _ := os.ReadFile(p)
	if err := json.Unmarshal(raw, &cur); err != nil {
		t.Fatalf("主文件不是合法 JSON: %v", err)
	}
	if cur.Listen != "127.0.0.1:9999" {
		t.Errorf("主文件未更新：%q", cur.Listen)
	}
}

// 内容不变时不该反复刷 .bak（否则连点保存会把回滚点冲掉）。
func TestSaveDoesNotTouchBakWhenUnchanged(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	st, _ := New(p)
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	// 先制造一个 .bak
	cfg := st.Get()
	cfg.Shell = "cmd.exe"
	_ = st.Save()
	bak := p + ".bak"
	stat1, err := os.Stat(bak)
	if err != nil {
		t.Fatalf(".bak 未生成: %v", err)
	}
	// 连续两次「无改动保存」
	_ = st.Save()
	_ = st.Save()
	stat2, err := os.Stat(bak)
	if err != nil {
		t.Fatal(err)
	}
	if !stat1.ModTime().Equal(stat2.ModTime()) {
		t.Error("内容未变时不应重写 .bak（会把回滚点冲掉）")
	}
}

// 落盘必须是合法的、可再次加载的配置（原子写的正向验证）。
func TestSavedConfigReloads(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	st, _ := New(p)
	cfg := st.Get()
	cfg.DefaultAgentID = "codex"
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	// 重新加载（模拟重启）
	st2, err := New(p)
	if err != nil {
		t.Fatalf("重新加载失败（说明写出的文件损坏）: %v", err)
	}
	if got := st2.Get().DefaultAgentID; got != "codex" {
		t.Errorf("重载后字段丢失：%q", got)
	}
}

// 写到一半的临时文件不应残留在目录里被误认成配置。
func TestNoLeftoverTmp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	st, _ := New(p)
	for i := 0; i < 5; i++ {
		_ = st.Save()
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("残留临时文件：%s", e.Name())
		}
	}
}