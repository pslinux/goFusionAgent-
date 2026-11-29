package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// handleForgotPassword 忘记密码：用恢复码重置密码（无需登录）。
// POST /api/auth/forgot {username, recoveryCode, newPassword}
// 安全约束：必须同时提供「用户名 + 未使用过的恢复码」，且新密码 ≥ 8 位。
// 成功后：旧恢复码全部作废、新恢复码下发一次、所有登录态失效。
func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	var body struct {
		Username     string `json:"username"`
		RecoveryCode string `json:"recoveryCode"`
		NewPassword  string `json:"newPassword"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || body.RecoveryCode == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "请输入用户名与恢复码"})
		return
	}
	if len(body.NewPassword) < 8 {
		writeJSON(w, 400, map[string]interface{}{"error": "新密码至少 8 位"})
		return
	}

	uid, err := s.auth.actorUserID(body.Username)
	if err != nil {
		// 不泄露「用户是否存在」：统一返回同一提示
		s.auditReq(r, "auth.forgot", body.Username, map[string]interface{}{"reason": "no_user"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "用户名或恢复码不正确"})
		return
	}
	// 校验恢复码
	if !s.auth.useRecoveryCode(uid, body.RecoveryCode) {
		s.auditReq(r, "auth.forgot", body.Username, map[string]interface{}{"reason": "bad_code"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "用户名或恢复码不正确"})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	if _, err := s.db.SQL().Exec(`UPDATE users SET password_hash=?, must_change_password=0 WHERE id=?`,
		string(hash), uid); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	// 所有旧登录态失效
	_, _ = s.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at=''`,
		time.Now().UTC().Format(time.RFC3339), uid)
	// 下发一批新恢复码（旧的已被本次消耗，其余也一并作废更安全）
	codes := newRecoveryCodes(10)
	_ = s.auth.saveRecoveryCodes(uid, codes)

	s.auditReq(r, "auth.forgot", body.Username, map[string]interface{}{"ok": true}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{
		"ok":            true,
		"message":       "密码已重置，请用新密码登录；以下是新的恢复码，请立即保存。",
		"recoveryCodes": codes,
	})
}

// handleChangePassword 修改密码（已登录）。若 must_change_password=1，改完即清除。
func (s *Server) handlePasswordChangeSelf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	if name == "" {
		writeJSON(w, 401, map[string]interface{}{"error": "未登录"})
		return
	}
	var body struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	if len(body.NewPassword) < 8 {
		writeJSON(w, 400, map[string]interface{}{"error": "新密码至少 8 位"})
		return
	}
	if body.OldPassword == body.NewPassword {
		writeJSON(w, 400, map[string]interface{}{"error": "新密码不能与原密码相同"})
		return
	}
	uid, uidErr := s.auth.actorUserID(name)
	if uidErr != nil {
		writeJSON(w, 400, map[string]interface{}{"error": uidErr.Error()})
		return
	}
	loginName, _ := s.auth.usernameByID(uid)
	if _, err := s.auth.verifyPassword(loginName, body.OldPassword); err != nil {
		s.auditReq(r, "auth.password.change", name, map[string]interface{}{"reason": "bad_old"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "原密码不正确"})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	if _, err := s.db.SQL().Exec(`UPDATE users SET password_hash=?, must_change_password=0 WHERE id=?`,
		string(hash), uid); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	s.auditReq(r, "auth.password.change", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

// handleMySessions 我的登录设备：列出当前账号的有效会话（不含令牌本身）。
// GET /api/auth/sessions
func (s *Server) handleMySessions(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	uid, err := s.auth.actorUserID(name)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	rows, err := s.db.SQL().Query(`SELECT token_hash, created_at, expires_at, COALESCE(revoked_at,''),
		COALESCE(ip,''), COALESCE(user_agent,'') FROM auth_sessions
		WHERE user_id=? ORDER BY created_at DESC LIMIT 50`, uid)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	defer rows.Close()

	// 标记当前会话：把请求带的令牌哈希与列表对比
	curHash := ""
	if c, e := r.Cookie(sessionCookie); e == nil && c.Value != "" {
		curHash = hashToken(c.Value)
	}
	now := time.Now()
	items := make([]map[string]interface{}, 0, 8)
	for rows.Next() {
		var th, created, expires, revoked, ip, ua string
		if err := rows.Scan(&th, &created, &expires, &revoked, &ip, &ua); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		active := revoked == ""
		if active {
			if exp, e := time.Parse(time.RFC3339, expires); e == nil && now.After(exp) {
				active = false
			}
		}
		items = append(items, map[string]interface{}{
			// 只回传哈希前缀作为标识，绝不回传可用令牌
			"id":        th[:12],
			"createdAt": created,
			"expiresAt": expires,
			"ip":        ip,
			"userAgent": ua,
			"active":    active,
			"current":   th == curHash,
		})
	}
	writeJSON(w, 200, map[string]interface{}{"items": items})
}

// handleRevokeSession 强制下线除当前外的会话，或按 id 指定。
// POST /api/auth/sessions/revoke {all: true} 或 {id: "xxxx"}
func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	uid, err := s.auth.actorUserID(name)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	var body struct {
		All bool   `json:"all"`
		ID  string `json:"id"`
	}
	_ = decodeBody(r, &body)

	curHash := ""
	if c, e := r.Cookie(sessionCookie); e == nil && c.Value != "" {
		curHash = hashToken(c.Value)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	if body.All {
		// 保留当前会话
		res, err := s.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=?
			WHERE user_id=? AND revoked_at='' AND token_hash<>?`, now, uid, curHash)
		if err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		n, _ := res.RowsAffected()
		s.auditReq(r, "auth.session.revoke", name, map[string]interface{}{"all": true, "n": n}, "ok", 0)
		writeJSON(w, 200, map[string]interface{}{"ok": true, "revoked": n})
		return
	}
	if body.ID == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "请提供要下线的会话 id，或使用 all=true"})
		return
	}
	// 只允许下线自己账号的会话：用 LIKE 匹配前 12 位标识
	res, err := s.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=?
		WHERE user_id=? AND revoked_at='' AND substr(token_hash,1,12)=?`, now, uid, body.ID)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	n, _ := res.RowsAffected()
	s.auditReq(r, "auth.session.revoke", name, map[string]interface{}{"id": body.ID, "n": n}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "revoked": n})
}

// mustChangePassword 判断当前用户是否被要求强制改密。
func (s *Server) mustChangePassword(r *http.Request) bool {
	if s.db == nil {
		return false
	}
	name := s.auth.currentUserName(r)
	if name == "" {
		return false
	}
	var v int
	err := s.db.SQL().QueryRow(`SELECT COALESCE(must_change_password,0) FROM users WHERE username=?`, name).Scan(&v)
	return err == nil && v != 0
}

// ChangePasswordGate 中间件：被标记为「必须改密」时，除改密与登出外的写操作一律拒绝。
// 只拦 GET 之外的请求，避免把登录页 / 静态资源也挡掉。
func (s *Server) ChangePasswordGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "/api/auth/") {
			next.ServeHTTP(w, r)
			return
		}
		if s.mustChangePassword(r) {
			writeJSON(w, 403, map[string]interface{}{
				"error":              "首次登录需先修改密码",
				"mustChangePassword": true,
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleRegenerateRecovery 重新生成一批恢复码（需当前密码）。
// POST /api/auth/recovery/regenerate {password}
func (s *Server) handleRegenerateRecovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	uid, err := s.auth.actorUserID(name)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	_ = decodeBody(r, &body)
	loginName, _ := s.auth.usernameByID(uid)
	if _, err := s.auth.verifyPassword(loginName, body.Password); err != nil {
		s.auditReq(r, "auth.recovery.regenerate", name, map[string]interface{}{"reason": "bad_password"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "密码不正确"})
		return
	}
	codes := newRecoveryCodes(10)
	if err := s.auth.saveRecoveryCodes(uid, codes); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	s.auditReq(r, "auth.recovery.regenerate", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "recoveryCodes": codes})
}

// meExtra 汇总 /api/auth/me 需要的账号状态（动态码绑定、强制改密、显示名、剩余恢复码）。
func (s *Server) meExtra(name string) map[string]interface{} {
	out := map[string]interface{}{}
	if s.db == nil || name == "" {
		return out
	}
	var uid int64
	var bound, display string
	var mustChange int
	err := s.db.SQL().QueryRow(`SELECT id, totp_bound_at, COALESCE(must_change_password,0),
		COALESCE(display_name,'') FROM users WHERE username=?`, name).
		Scan(&uid, &bound, &mustChange, &display)
	if err != nil {
		return out
	}
	out["totpBound"] = bound != ""
	out["totpBoundAt"] = bound
	out["mustChangePassword"] = mustChange != 0
	if display != "" {
		out["displayName"] = display
	}
	var left int
	_ = s.db.SQL().QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE user_id=? AND used_at=''`, uid).Scan(&left)
	out["recoveryLeft"] = left
	return out
}

var _ = json.Marshal
var _ = strconv.Itoa
