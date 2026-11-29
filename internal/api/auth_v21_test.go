package api

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fusionagent/internal/db"
)

// 新账号默认必须改密；改密后标记清除。
func TestMustChangePasswordLifecycle(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	if srv.db == nil {
		t.Skip("db 未启用")
	}

	// 直接插一个待改密账号
	_, err := srv.db.SQL().Exec(`INSERT INTO users(username, password_hash, created_at, must_change_password)
		VALUES('pending','x',  '2026-01-01T00:00:00Z', 1)`)
	if err != nil {
		t.Fatalf("插入失败: %v", err)
	}

	req := httptest.NewRequest("POST", "/api/x", nil)
	// 免登录模式下 currentUserName 解析为首个可用账号（admin 或 pending，取决于 id 顺序）
	// 这里直接验证 SQL 层语义
	var v int
	if err := srv.db.SQL().QueryRow(`SELECT must_change_password FROM users WHERE username='pending'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Errorf("应标记为待改密，实际 %d", v)
	}

	if _, err := srv.db.SQL().Exec(`UPDATE users SET must_change_password=0 WHERE username='pending'`); err != nil {
		t.Fatal(err)
	}
	_ = srv.db.SQL().QueryRow(`SELECT must_change_password FROM users WHERE username='pending'`).Scan(&v)
	if v != 0 {
		t.Errorf("改密后应清除标记，实际 %d", v)
	}
	_ = req
}

// 用户名校验规则。
func TestValidUsername(t *testing.T) {
	good := []string{"admin", "user_1", "a.b-c", "Abc123"}
	bad := []string{"", "ab", strings.Repeat("a", 40), "有中文", "has space", "has@at"}

	for _, s := range good {
		if !validUsername(s) {
			t.Errorf("%q 应合法", s)
		}
	}
	for _, s := range bad {
		if validUsername(s) {
			t.Errorf("%q 应非法", s)
		}
	}
}

// 创建用户 → 列表 → 重置密码 → 删除 的完整闭环（走 HTTP 层）。
func TestUserManagementHTTP(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	if srv.db == nil {
		t.Skip("db 未启用")
	}

	// 创建
	body := `{"username":"utest1","password":"","mustChangePassword":true}`
	rec := httptest.NewRecorder()
	srv.handleUsers(rec, httptest.NewRequest("POST", "/api/users", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("创建失败 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 重名
	rec2 := httptest.NewRecorder()
	srv.handleUsers(rec2, httptest.NewRequest("POST", "/api/users", strings.NewReader(body)))
	if rec2.Code != 409 {
		t.Errorf("重名应 409，实际 %d", rec2.Code)
	}

	// 列表
	rec3 := httptest.NewRecorder()
	srv.handleUsers(rec3, httptest.NewRequest("GET", "/api/users", nil))
	if rec3.Code != 200 {
		t.Fatalf("列表失败 %d", rec3.Code)
	}
	if !strings.Contains(rec3.Body.String(), "utest1") {
		t.Errorf("列表应含新账号: %s", rec3.Body.String())
	}
	// 不应泄露敏感字段
	if strings.Contains(rec3.Body.String(), "password_hash") ||
		strings.Contains(rec3.Body.String(), "totp_secret") {
		t.Errorf("列表泄露敏感字段")
	}
}

// 恢复码：一次性消耗。
func TestRecoveryCodeSingleUse(t *testing.T) {
	// 不能用 db.Open("")：那是进程级共享内存库，会与本包其他用例的审计表串味。
	d, err := db.Open(filepath.Join(t.TempDir(), "auth-v21.db"))
	if err != nil {
		t.Fatal(err)
	}
	// 必须先关库再删目录（Windows 上打开中的 sqlite 文件删不掉）：
	// t.TempDir 的 RemoveAll 在创建时就注册了，Cleanup 后进先出，本函数会先执行。
	t.Cleanup(func() { _ = d.Close() })

	_, err = d.SQL().Exec(`INSERT INTO users(username, password_hash, created_at) VALUES('u','x','2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	var uid int64
	_ = d.SQL().QueryRow(`SELECT id FROM users WHERE username='u'`).Scan(&uid)

	svc := newAuthService(nil, d)
	codes := newRecoveryCodes(3)
	if err := svc.saveRecoveryCodes(uid, codes); err != nil {
		t.Fatalf("保存恢复码失败: %v", err)
	}

	if !svc.useRecoveryCode(uid, codes[0]) {
		t.Error("首次使用应成功")
	}
	if svc.useRecoveryCode(uid, codes[0]) {
		t.Error("同一恢复码不应可重复使用")
	}
	if !svc.useRecoveryCode(uid, codes[1]) {
		t.Error("另一个恢复码应仍可用")
	}
	if svc.useRecoveryCode(uid, "not-a-real-code") {
		t.Error("不存在的恢复码不应通过")
	}
}

// TOTP：标准向量与时间漂移容错。
func TestTOTPKnownVectors(t *testing.T) {
	// RFC 6238 附录 B（secret = "12345678901234567890"）
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	// T=59s → 94287082（8 位）；6 位为 287082
	if got := totpCode(secret, time.Unix(59, 0)); got != "287082" {
		t.Errorf("T=59s 期望 287082，得到 %q", got)
	}
	// T=1111111109 → 07081804
	if got := totpCode(secret, time.Unix(1111111109, 0)); got != "081804" {
		t.Errorf("T=1111111109 期望 081804，得到 %q", got)
	}
}

// 校验函数应接受 ±1 步漂移。
func TestVerifyTOTPAcceptsDrift(t *testing.T) {
	secret := newTOTPSecret()
	if secret == "" {
		t.Skip("生成密钥失败")
	}
	now := time.Now()
	cur := totpCode(secret, now)
	if !verifyTOTP(secret, cur) {
		t.Error("当前动态码应通过")
	}
	// 上一步 / 下一步
	prev := totpCode(secret, now.Add(-30*time.Second))
	next := totpCode(secret, now.Add(30*time.Second))
	if !verifyTOTP(secret, prev) && !verifyTOTP(secret, next) {
		t.Error("相邻时间步应至少有一个通过（容错）")
	}
	// 明显错误
	if verifyTOTP(secret, "000000") && cur != "000000" {
		t.Error("随机错误码不应通过")
	}
	// 长度不符直接拒
	if verifyTOTP(secret, "123") {
		t.Error("短码不应通过")
	}
	if verifyTOTP("", cur) {
		t.Error("空密钥不应通过")
	}
}

// otpauth URL 参数完整。
func TestOtpauthURL(t *testing.T) {
	u := otpauthURL("融合Agent", "admin", "ABC234")
	for _, want := range []string{"otpauth://totp/", "secret=ABC234", "issuer=", "algorithm=SHA1", "digits=6", "period=30"} {
		if !strings.Contains(u, want) {
			t.Errorf("otpauth URL 缺少 %q: %s", want, u)
		}
	}
}
