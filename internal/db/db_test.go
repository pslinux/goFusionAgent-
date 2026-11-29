package db

import (
	"testing"
	"time"
)

func TestOpenAndMigrate(t *testing.T) {
	d, err := Open("")
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	defer d.Close()

	if got := d.SchemaVersion(); got < 1 {
		t.Fatalf("迁移未执行，schemaVersion=%d", got)
	}
	before := d.SchemaVersion()
	// 再次迁移应幂等
	if err := d.migrate(); err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}
	if got := d.SchemaVersion(); got != before {
		t.Fatalf("重复迁移后版本变化: %d -> %d", before, got)
	}
}

func TestAuditInsertListFilter(t *testing.T) {
	d, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	entries := []AuditEntry{
		{Action: "terminal.create", Actor: "local", Target: "tab-1", Result: "ok"},
		{Action: "gateway.forward", Actor: "local", Target: "/v1/chat/completions", Result: "ok"},
		{Action: "auth.login", Actor: "admin", Target: "", Result: "fail", Detail: "bad password"},
	}
	for _, e := range entries {
		if err := d.InsertAudit(e); err != nil {
			t.Fatalf("插入审计失败: %v", err)
		}
	}

	all, total, err := d.ListAudit(AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("应有 3 条，得到 total=%d len=%d", total, len(all))
	}
	// 默认按 id 倒序
	if all[0].Action != "auth.login" {
		t.Errorf("排序错误，首条为 %s", all[0].Action)
	}

	failOnly, n, err := d.ListAudit(AuditFilter{Result: "fail"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || failOnly[0].Action != "auth.login" {
		t.Fatalf("result 过滤失败: n=%d", n)
	}

	q, n, err := d.ListAudit(AuditFilter{Q: "gateway"})
	if err != nil || n != 1 || q[0].Action != "gateway.forward" {
		t.Fatalf("关键词过滤失败: n=%d err=%v", n, err)
	}

	acts, err := d.AuditActions()
	if err != nil || len(acts) != 3 {
		t.Fatalf("动作聚合失败: %v %d", err, len(acts))
	}

	// 分页
	page, _, err := d.ListAudit(AuditFilter{Limit: 2, Offset: 1})
	if err != nil || len(page) != 2 {
		t.Fatalf("分页失败: %v len=%d", err, len(page))
	}
}

func TestPurgeAudit(t *testing.T) {
	d, _ := Open("")
	defer d.Close()

	old := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	fresh := time.Now().UTC().Format(time.RFC3339)
	_ = d.InsertAudit(AuditEntry{TS: old, Action: "old"})
	_ = d.InsertAudit(AuditEntry{TS: fresh, Action: "fresh"})

	cut := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	n, err := d.PurgeAudit(cut)
	if err != nil || n != 1 {
		t.Fatalf("清理失败: n=%d err=%v", n, err)
	}
	left, total, _ := d.ListAudit(AuditFilter{})
	if total != 1 || left[0].Action != "fresh" {
		t.Fatalf("清理结果不对: total=%d", total)
	}
}

func TestSessionsLifecycle(t *testing.T) {
	d, _ := Open("")
	defer d.Close()

	s := TerminalSession{ID: "tab-1", AgentID: "fusion", AgentName: "Fusion", Dir: "D:/x", Title: "T1"}
	if err := d.UpsertSessionStart(s); err != nil {
		t.Fatal(err)
	}
	if err := d.CloseSession("tab-1", 0, 1024); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetSession("tab-1")
	if err != nil {
		t.Fatalf("读取会话失败: %v", err)
	}
	if got.EndedAt == "" || got.BytesOut != 1024 {
		t.Errorf("会话结束信息未写入: %+v", got)
	}
	if got.StartedAt == "" {
		t.Errorf("开始时间未写入")
	}

	_, err = d.GetSession("nope")
	if err != ErrNotFound {
		t.Errorf("不存在的会话应返回 ErrNotFound，得到 %v", err)
	}

	list, total, err := d.ListSessions("fusion", "", 10, 0)
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("会话列表异常: total=%d err=%v", total, err)
	}
	if _, total, _ := d.ListSessions("other", "", 10, 0); total != 0 {
		t.Errorf("agent 过滤无效: %d", total)
	}
}

func TestSettingsAndVersions(t *testing.T) {
	d, _ := Open("")
	defer d.Close()

	if _, ok := d.GetSetting("k"); ok {
		t.Errorf("空库不应有该键")
	}
	if err := d.SetSetting("k", "v1"); err != nil {
		t.Fatal(err)
	}
	if v, ok := d.GetSetting("k"); !ok || v != "v1" {
		t.Errorf("写入后读取失败: %q %v", v, ok)
	}
	_ = d.SetSetting("k", "v2")
	if v, _ := d.GetSetting("k"); v != "v2" {
		t.Errorf("覆盖失败: %q", v)
	}

	v := AgentVersion{AgentID: "codex", Version: "0.163.0", Manager: "mise"}
	if err := d.SaveAgentVersion(v); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetAgentVersion("codex")
	if err != nil || got.Version != "0.163.0" {
		t.Fatalf("版本记录读取失败: %v %+v", err, got)
	}
	// 升级时间保留：第二次写入 upgraded_at 为空时不应清空
	_ = d.SaveAgentVersion(AgentVersion{AgentID: "codex", Version: "0.164.0"})
	got, _ = d.GetAgentVersion("codex")
	if got.Version != "0.164.0" {
		t.Errorf("版本未更新: %+v", got)
	}

	if _, err := d.GetAgentVersion("nope"); err != ErrNotFound {
		t.Errorf("不存在应返回 ErrNotFound，得到 %v", err)
	}
	if list, err := d.ListAgentVersions(); err != nil || len(list) != 1 {
		t.Errorf("列表异常: %v %d", err, len(list))
	}
}

func TestStats(t *testing.T) {
	d, _ := Open("")
	defer d.Close()
	_ = d.InsertAudit(AuditEntry{Action: "x"})
	st := d.Stats()
	if st["schemaVersion"].(int) < 1 {
		t.Errorf("stats 缺少 schemaVersion")
	}
	counts, ok := st["counts"].(map[string]int)
	if !ok || counts["audit_log"] != 1 {
		t.Errorf("stats counts 不对: %+v", st)
	}
}

func TestSplitStatements(t *testing.T) {
	got := splitStatements("a;b;\n ;c")
	if len(got) != 3 {
		t.Fatalf("切分错误: %#v", got)
	}
	if splitStatements("") != nil && len(splitStatements("")) != 0 {
		t.Errorf("空脚本应返回空切片")
	}
}
