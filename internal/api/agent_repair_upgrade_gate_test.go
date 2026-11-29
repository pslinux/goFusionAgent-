package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// 「升级」只能治「版本本身有问题」。
// 曾经用 verdict == "broken" 当触发条件，而 smoke 偶发失败也会让 verdict 变 broken，
// 于是「本来就好的 Agent」被真的执行了 `mise upgrade claude@latest`：
// 联网、改用户环境、一次修复从 20 秒变几十秒（实测抓到）。
func TestUpgradeOnlyWhenVersionItemFailed(t *testing.T) {
	cases := []struct {
		name  string
		items []DiagItem
		want  bool
	}{
		{
			name: "版本命令失败 → 该升级",
			items: []DiagItem{
				{Key: "command", Status: "ok"},
				{Key: "version", Status: "fail"},
			},
			want: true,
		},
		{
			name: "只有 smoke 失败（版本正常）→ 不该升级",
			items: []DiagItem{
				{Key: "command", Status: "ok"},
				{Key: "version", Status: "ok"},
				{Key: "smoke", Status: "fail"},
			},
			want: false,
		},
		{
			name: "命令缺失 → 要装不要升",
			items: []DiagItem{
				{Key: "command", Status: "fail"},
				{Key: "version", Status: "fail"},
			},
			want: false,
		},
		{
			name: "提供方缺失 → 升级治不了",
			items: []DiagItem{
				{Key: "command", Status: "ok"},
				{Key: "version", Status: "ok"},
				{Key: "provider", Status: "fail"},
			},
			want: false,
		},
		{
			name: "全部通过 → 不升级",
			items: []DiagItem{
				{Key: "command", Status: "ok"},
				{Key: "version", Status: "ok"},
				{Key: "smoke", Status: "ok"},
			},
			want: false,
		},
		{
			name:  "内置 Agent（无 command/version 项）→ 不升级",
			items: []DiagItem{{Key: "builtin", Status: "ok"}},
			want:  false,
		},
		{
			name: "版本项 warn（命令能跑但没解析出版本号）→ 不升级",
			items: []DiagItem{
				{Key: "command", Status: "ok"},
				{Key: "version", Status: "warn"},
			},
			want: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := upgradeIsTheFix(DiagReport{Items: c.items}); got != c.want {
				t.Errorf("upgradeIsTheFix = %v，期望 %v", got, c.want)
			}
		})
	}
}

// 修配置成功时，「按需升级」这一步必须显式说明「不需要升级」，
// 否则用户看到修复里有一步叫「升级」却什么也没发生，会以为是静默失败。
func TestRepairSkipsUpgradeAndSaysSo(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	srv.probeVersionFn = func(ref agentRef) AgentVersionInfo {
		return AgentVersionInfo{AgentID: ref.ID, Installed: true, Version: "1.0.0", CanUpgrade: true,
			UpgradeCmd: "echo SHOULD-NOT-RUN"}
	}
	rec := httptest.NewRecorder()
	srv.handleRepair(rec, httptest.NewRequest("POST", "/api/agents/fusion/repair", nil), "fusion")
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	var res RepairResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	for _, st := range res.Steps {
		if st.Action != "upgrade" {
			continue
		}
		if st.Changed {
			t.Error("内置 Agent 的修复不应标记环境被改动")
		}
		if !containsAny(st.Detail, "无需升级", "复测已通过", "没有可升级") {
			t.Errorf("升级步骤应说明不需要升级，实际 %q", st.Detail)
		}
		return
	}
	t.Fatal("缺少「按需升级」步骤（用户需要看到这一步为什么被跳过）")
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if sub != "" && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}