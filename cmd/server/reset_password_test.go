package main

import (
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"fusionagent/internal/db"
)

// reset-password 的测试（对应需求 47：忘记密码时的自救通道）。
//
// 为什么这条必须测：它是管理员**唯一**的带外恢复手段。
// 一旦它坏了（比如只改了内存没落库、或没踢掉旧会话），
// 用户就真的进不来了，而界面上看不出任何异常。

func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "fusionagent.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// seedUser 插入一个账号并返回它的 id。
func seedUser(t *testing.T, d *db.DB, name, pass string) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.SQL().Exec(
		`INSERT INTO users(username, password_hash, must_change_password, disabled, created_at)
		 VALUES(?,?,0,0,'2026-01-01T00:00:00Z')`, name, string(hash))
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestResetPasswordChangesHashAndClearsFlags(t *testing.T) {
	d := newTestDB(t)
	id := seedUser(t, d, "admin", "OldPass123")
	// 先弄成「需要改密 + 被停用」，验证重置会一并清理
	if _, err := d.SQL().Exec(`UPDATE users SET must_change_password=1, disabled=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}

	lines, err := resetPassword(d, resetOptions{
		User: "admin", Password: "NewPass123", RequireChange: true, ResetTotp: true,
	})
	if err != nil {
		t.Fatalf("resetPassword: %v", err)
	}
	if len(lines) == 0 {
		t.Fatal("应返回可读输出")
	}

	var hash string
	var mustChange, disabled int
	if err := d.SQL().QueryRow(
		`SELECT password_hash, must_change_password, disabled FROM users WHERE id=?`, id,
	).Scan(&hash, &mustChange, &disabled); err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("NewPass123")) != nil {
		t.Error("密码未被更新为新密码")
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("OldPass123")) == nil {
		t.Error("旧密码仍然可用")
	}
	if mustChange != 1 {
		t.Error("require-change=true 时应标记下次改密")
	}
	if disabled != 0 {
		t.Error("重置后应解除停用（否则还是登录不了）")
	}
}

// 重置必须踢掉所有旧会话：否则「改了密码但别人还登着」。
func TestResetPasswordRevokesSessions(t *testing.T) {
	d := newTestDB(t)
	id := seedUser(t, d, "admin", "OldPass123")
	if _, err := d.SQL().Exec(
		`INSERT INTO auth_sessions(token_hash, user_id, created_at, expires_at, revoked_at)
		 VALUES('h1', ?, '2026-01-01T00:00:00Z', '2099-01-01T00:00:00Z', '')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := resetPassword(d, resetOptions{User: "admin", Password: "NewPass123", RequireChange: false, ResetTotp: false}); err != nil {
		t.Fatal(err)
	}
	var revoked string
	if err := d.SQL().QueryRow(`SELECT revoked_at FROM auth_sessions WHERE token_hash='h1'`).Scan(&revoked); err != nil {
		t.Fatal(err)
	}
	if revoked == "" {
		t.Error("重置后旧会话必须被撤销")
	}
}

// 动态码丢了也要能进：reset-totp 要真的清掉密钥与恢复码。
func TestResetPasswordClearsTOTP(t *testing.T) {
	d := newTestDB(t)
	id := seedUser(t, d, "admin", "OldPass123")
	if _, err := d.SQL().Exec(`UPDATE users SET totp_secret='ABC', totp_bound_at='2026-01-01T00:00:00Z' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SQL().Exec(`INSERT INTO recovery_codes(user_id, code_hash) VALUES(?, 'rc1')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := resetPassword(d, resetOptions{User: "admin", Password: "NewPass123", RequireChange: true, ResetTotp: true}); err != nil {
		t.Fatal(err)
	}
	var secret string
	if err := d.SQL().QueryRow(`SELECT totp_secret FROM users WHERE id=?`, id).Scan(&secret); err != nil {
		t.Fatal(err)
	}
	if secret != "" {
		t.Errorf("动态码应被解绑，实际 secret=%q", secret)
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE user_id=?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("恢复码应被清空，实际剩 %d 个", n)
	}
}

// ResetTotp=false 时必须保留动态码（有人只是想换密码，不想重绑）。
func TestResetPasswordKeepsTOTPWhenAsked(t *testing.T) {
	d := newTestDB(t)
	id := seedUser(t, d, "admin", "OldPass123")
	if _, err := d.SQL().Exec(`UPDATE users SET totp_secret='ABC' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := resetPassword(d, resetOptions{User: "admin", Password: "NewPass123", ResetTotp: false}); err != nil {
		t.Fatal(err)
	}
	var secret string
	if err := d.SQL().QueryRow(`SELECT totp_secret FROM users WHERE id=?`, id).Scan(&secret); err != nil {
		t.Fatal(err)
	}
	if secret != "ABC" {
		t.Errorf("未要求解绑时应保留动态码，实际 %q", secret)
	}
}

// 弱密码直接拒绝：这条命令权限很高，不能顺手把库里的密码改成 "123"。
func TestResetPasswordRejectsShortPassword(t *testing.T) {
	d := newTestDB(t)
	seedUser(t, d, "admin", "OldPass123")
	_, err := resetPassword(d, resetOptions{User: "admin", Password: "123"})
	if err == nil {
		t.Fatal("短密码必须被拒绝")
	}
	if _, ok := err.(errResetUsage); !ok {
		t.Errorf("应返回用法错误（退出码 2），实际 %T", err)
	}
}

// 账号不存在要报错而不是静默创建一个（那会掩盖「-user 拼错了」）。
func TestResetPasswordUnknownUser(t *testing.T) {
	d := newTestDB(t)
	seedUser(t, d, "admin", "OldPass123")
	_, err := resetPassword(d, resetOptions{User: "nobody", Password: "NewPass123"})
	if err == nil {
		t.Fatal("不存在的账号应报错")
	}
	var n int
	if err := d.SQL().QueryRow(`SELECT COUNT(*) FROM users WHERE username='nobody'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("不应静默创建账号")
	}
}