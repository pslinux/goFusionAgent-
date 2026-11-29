package api

import (
	"os"
	"path/filepath"
	"testing"

	"fusionagent/internal/config"
)

// 「全部同意」的接口契约（v3.4.0）。
//
// 失败方式：接口返回 200 但运行时的标志没改，或状态读回来是错的——
// 前者让用户「点了没反应」，后者让顶栏显示与实际不一致。
// 所以每条都同时断言「返回体」与「再读一次状态」。

func allowAllTestServer(t *testing.T) (*Server, *agentChat) {
	t.Helper()
	dir := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = append(c.Tree, config.TreeNode{Path: dir, AgentID: "__shell__", Agent: "Shell"})
	})
	srv.artifacts = &artifactLedger{path: filepath.Join(t.TempDir(), "artifacts.json")}
	c, err := srv.ensureChat("", dir, "")
	if err != nil {
		t.Fatalf("ensureChat: %v", err)
	}
	return srv, c
}

func TestAgentPermissionsDefaultOff(t *testing.T) {
	srv, c := allowAllTestServer(t)
	mux := newMux(srv)
	rec := doReq(mux, "GET", "/api/agent/permissions?sessionId="+c.Session.ID, nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	p, _ := body["permission"].(map[string]any)
	if p == nil {
		t.Fatalf("缺少 permission：%s", rec.Body.String())
	}
	if p["allowAll"] != false {
		t.Errorf("默认必须是关闭，实际 %v", p["allowAll"])
	}
}

func TestAgentPermissionsToggle(t *testing.T) {
	srv, c := allowAllTestServer(t)
	mux := newMux(srv)

	rec := doReq(mux, "POST", "/api/agent/permissions", map[string]any{
		"sessionId": c.Session.ID, "allowAll": true,
	})
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	p, _ := decodeMap(rec.Body.Bytes())["permission"].(map[string]any)
	if p["allowAll"] != true {
		t.Fatalf("返回体应反映已开启：%v", p)
	}
	// 关键：运行时真的变了（不是只回了一个漂亮 JSON）
	if !c.Runtime.AllowAll() {
		t.Fatal("运行时标志未生效")
	}
	if p["fullySilent"] != false {
		t.Error("只开常规放行时不应声称完全静默")
	}
	if w, _ := p["warning"].(string); w == "" {
		t.Error("必须解释「高危仍会问」")
	}

	// 连高危一起放行
	rec = doReq(mux, "POST", "/api/agent/permissions", map[string]any{
		"sessionId": c.Session.ID, "allowAll": true, "allowAllDanger": true,
	})
	p, _ = decodeMap(rec.Body.Bytes())["permission"].(map[string]any)
	if p["fullySilent"] != true {
		t.Fatalf("应完全静默：%v", p)
	}
	if w, _ := p["warning"].(string); w != "" {
		t.Errorf("完全静默时不该再有警告：%q", w)
	}

	// 关闭：两个开关都要归零
	rec = doReq(mux, "POST", "/api/agent/permissions", map[string]any{
		"sessionId": c.Session.ID, "allowAll": false,
	})
	p, _ = decodeMap(rec.Body.Bytes())["permission"].(map[string]any)
	if p["allowAll"] != false || p["allowAllDanger"] != false {
		t.Fatalf("关闭后应全部关闭：%v", p)
	}
	if c.Runtime.DangerAllowed() {
		t.Fatal("关闭 allowAll 后高危放行必须一起关闭")
	}
}

// state 接口要带 permission：否则刷新页面顶栏就不知道该显示什么。
func TestAgentStateExposesPermission(t *testing.T) {
	srv, c := allowAllTestServer(t)
	c.Runtime.SetAllowAll(true, false)
	mux := newMux(srv)
	rec := doReq(mux, "GET", "/api/agent/state?sessionId="+c.Session.ID+"&dir="+urlQueryEscape(c.Session.WorkDir), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d", rec.Code)
	}
	body := decodeMap(rec.Body.Bytes())
	p, _ := body["permission"].(map[string]any)
	if p == nil {
		t.Fatalf("state 缺少 permission：%s", rec.Body.String())
	}
	if p["allowAll"] != true {
		t.Errorf("state 应反映已开启，实际 %v", p["allowAll"])
	}
}

// 审批回传带 allowAll：应当把会话开关打开（这是确认卡片上「全部同意」的落地）。
func TestApproveWithAllowAllTurnsOnSessionFlag(t *testing.T) {
	srv, c := allowAllTestServer(t)
	mux := newMux(srv)

	// 造一个待确认请求
	go func() { _, _, _ = (&chatbotApprover{c: c}).Approve(approvalReqForTest()) }()
	waitPending(t, c, 1)
	id := firstPendingID(t, c)

	rec := doReq(mux, "POST", "/api/agent/approve", map[string]any{
		"sessionId": c.Session.ID, "id": id, "allow": true, "allowAll": true,
	})
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !c.Runtime.AllowAll() {
		t.Fatal("确认卡片上的「全部同意」应把会话开关打开")
	}
	if c.Runtime.DangerAllowed() {
		t.Fatal("只选「全部同意」不应顺带放行高危")
	}
}

// 拒绝时不应打开开关（用户点「拒绝」不能让后面全部放行）。
func TestApproveDeniedDoesNotTurnOnAllowAll(t *testing.T) {
	srv, c := allowAllTestServer(t)
	mux := newMux(srv)
	go func() { _, _, _ = (&chatbotApprover{c: c}).Approve(approvalReqForTest()) }()
	waitPending(t, c, 1)
	id := firstPendingID(t, c)

	doReq(mux, "POST", "/api/agent/approve", map[string]any{
		"sessionId": c.Session.ID, "id": id, "allow": false, "allowAll": true,
	})
	if c.Runtime.AllowAll() {
		t.Fatal("拒绝时不能因为带了 allowAll 就把开关打开")
	}
}

func TestAgentPermissionsUnknownSessionIs404(t *testing.T) {
	srv, _ := allowAllTestServer(t)
	mux := newMux(srv)
	// GET 会按需创建会话（与 state 一致）；这里验证的是 POST 传不存在会话时的行为：
	// ensureChat 对未知 id 会报错 → 400（可读原因），不是 500。
	rec := doReq(mux, "POST", "/api/agent/permissions", map[string]any{
		"sessionId": "s-does-not-exist", "allowAll": true,
	})
	if rec.Code != 400 && rec.Code != 404 {
		t.Fatalf("未知会话应 400/404，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if msg, _ := decodeMap(rec.Body.Bytes())["error"].(string); msg == "" {
		t.Error("必须带可读 error")
	}
}

func TestAgentPermissionsMethodNotAllowed(t *testing.T) {
	srv, _ := allowAllTestServer(t)
	mux := newMux(srv)
	rec := doReq(mux, "DELETE", "/api/agent/permissions", nil)
	if rec.Code != 405 {
		t.Fatalf("DELETE 应 405，实际 %d", rec.Code)
	}
}

// 顺带钉住：权限接口不依赖文件存在，工作目录可写即可。
func TestAgentPermissionsWorksInFreshDir(t *testing.T) {
	srv, c := allowAllTestServer(t)
	if _, err := os.Stat(c.Session.WorkDir); err != nil {
		t.Fatalf("工作目录应存在：%v", err)
	}
	c.Runtime.SetAllowAll(true, false)
	if !c.Runtime.AllowAll() {
		t.Fatal("运行时开关应可设置")
	}
	_ = srv
}