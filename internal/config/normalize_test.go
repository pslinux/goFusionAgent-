package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// 集合字段永不为 null —— 从源头（配置）保证。
//
// 这条曾经在运行期被抓到：keepAlive.files 是 nil 时，配置落盘成 null，
// /api/keepalive 原样返回 null，前端 `.forEach` 直接崩。
// 修在 Normalize() 里，比在每个 handler 里兜底更可靠。
func TestNormalizeNeverLeavesNilSlices(t *testing.T) {
	c := &Config{}
	c.Normalize()

	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(raw)
	for _, bad := range []string{
		`"files":null`,
		`"agents":null`,
		`"tree":null`,
		`"providers":null`,
	} {
		if strings.Contains(s, bad) {
			t.Errorf("配置序列化出现 %s（应为 []）：%s", bad, s)
		}
	}
	if c.KeepAlive.Files == nil {
		t.Error("KeepAlive.Files 仍为 nil")
	}
}

// 迁移链：空配置从 v0 一路补到当前版本，且默认值符合宣称。
func TestNormalizeMigrationDefaults(t *testing.T) {
	c := &Config{Version: 0}
	c.Normalize()

	if !c.KeepAlive.Enabled {
		t.Error("v8 迁移应把 keepAlive 置为开启")
	}
	if !c.Inspector.Enabled {
		t.Error("v9 迁移应把 inspector 置为开启")
	}
	if c.Inspector.IntervalMinutes != 10 {
		t.Errorf("巡检默认应为 10 分钟，实际 %d", c.Inspector.IntervalMinutes)
	}
	if c.Version != CurrentVersion {
		t.Errorf("版本应升到 %d，实际 %d", CurrentVersion, c.Version)
	}
	// 用户主动关闭后不应被「迁移」重新打开：这里用「已完成迁移」的配置验证
	c2 := Default()
	c2.Version = CurrentVersion
	c2.KeepAlive.Enabled = false
	c2.Inspector.Enabled = false
	c2.Normalize()
	if c2.KeepAlive.Enabled {
		t.Error("已迁移的配置不应被重新打开 keepAlive")
	}
	if c2.Inspector.Enabled {
		t.Error("已迁移的配置不应被重新打开 inspector")
	}
}

// 非法周期必须被收敛（用户手改配置也安全）。
func TestInspectorIntervalClamp(t *testing.T) {
	for _, in := range []int{-1, 0, 1, 1440, 99999} {
		c := &Config{Version: CurrentVersion, Inspector: Inspector{IntervalMinutes: in}}
		c.Normalize()
		if c.Inspector.IntervalMinutes < 1 || c.Inspector.IntervalMinutes > 1440 {
			t.Errorf("interval %d 未被收敛，结果 %d", in, c.Inspector.IntervalMinutes)
		}
	}
}