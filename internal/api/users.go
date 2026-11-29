package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// UserInfo 是返回给前端的安全视图（绝不包含密码哈希与 TOTP 密钥）。
type UserInfo struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"displayName"`
	TOTPBound    bool   `json:"totpBound"`
	TOTPBoundAt  string `json:"totpBoundAt"`
	CreatedAt    string `json:"createdAt"`
	LastLoginAt  string `json:"lastLoginAt"`
	LastLoginIP  string `json:"lastLoginIp"`
	Disabled     bool   `json:"disabled"`
	MustChangePW bool   `json:"mustChangePassword"`
	RecoveryLeft int    `json:"recoveryLeft"`
}

// handleUsers 用户管理：列表 / 新建 / 删除 / 重置密码 / 启停。
//
//	GET    /api/users                 列表
//	POST   /api/users                 新建 {username, password, displayName}
//	POST   /api/users/:id/reset       重置密码 → 返回新密码并把 must_change_password 置 1
//	POST   /api/users/:id/disable     停用 / 启用（body: {disabled:true|false}）
//	DELETE /api/users/:id             删除（不能删自己、不能删最后一个可用账号）
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/users"), "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			s.listUsers(w, r)
		case http.MethodPost:
			s.createUser(w, r)
		default:
			writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		}
		return
	}

	parts := strings.Split(rest, "/")
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "用户 id 非法"})
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch {
	case action == "reset" && r.Method == http.MethodPost:
		s.resetUserPassword(w, r, id)
	case action == "disable" && r.Method == http.MethodPost:
		s.toggleUserDisabled(w, r, id)
	case action == "" && r.Method == http.MethodDelete:
		s.deleteUser(w, r, id)
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}

// listUsers 返回所有账号（不含任何密钥）。
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.SQL().Query(`SELECT id, username, COALESCE(display_name,''), totp_secret, totp_bound_at,
		created_at, COALESCE(last_login_at,''), COALESCE(last_login_ip,''), disabled,
		COALESCE(must_change_password,0) FROM users ORDER BY id`)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	defer rows.Close()

	out := make([]UserInfo, 0, 8)
	for rows.Next() {
		var u UserInfo
		var secret string
		var disabled, mustChange int
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &secret, &u.TOTPBoundAt,
			&u.CreatedAt, &u.LastLoginAt, &u.LastLoginIP, &disabled, &mustChange); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		u.TOTPBound = secret != ""
		u.Disabled = disabled != 0
		u.MustChangePW = mustChange != 0
		// 剩余可用恢复码数量
		var left int
		_ = s.db.SQL().QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE user_id=? AND used_at=''`, u.ID).Scan(&left)
		u.RecoveryLeft = left
		out = append(out, u)
	}
	writeJSON(w, 200, map[string]interface{}{"items": out, "current": s.auth.currentUserName(r)})
}

// createUser 新建账号。首次密码由管理员设定，并要求用户首次登录后修改。
func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"displayName"`
		MustChange  *bool  `json:"mustChangePassword"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	name := strings.TrimSpace(body.Username)
	if name == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "请输入用户名"})
		return
	}
	if !validUsername(name) {
		writeJSON(w, 400, map[string]interface{}{"error": "用户名只能包含字母、数字、下划线、点与短横线（3-32 位）"})
		return
	}
	pass := body.Password
	if pass == "" {
		pass = randomPassword(14)
	}
	if len(pass) < 8 {
		writeJSON(w, 400, map[string]interface{}{"error": "密码至少 8 位"})
		return
	}
	mustChange := 1
	if body.MustChange != nil && !*body.MustChange {
		mustChange = 0
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	res, err := s.db.SQL().Exec(`INSERT INTO users(username, password_hash, display_name, created_at, must_change_password)
		VALUES(?,?,?,?,?)`, name, string(hash), strings.TrimSpace(body.DisplayName),
		time.Now().UTC().Format(time.RFC3339), mustChange)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeJSON(w, 409, map[string]interface{}{"error": "该用户名已存在"})
			return
		}
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	id, _ := res.LastInsertId()
	s.auditReq(r, "auth.user.create", name, map[string]interface{}{"id": id}, "ok", 0)

	// 密码只在创建时回传一次（管理员需要告知用户）
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "id": id, "username": name, "password": pass,
		"mustChangePassword": mustChange != 0,
	})
}

// resetUserPassword 由管理员重置密码：生成随机密码并把 must_change_password 置 1。
func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request, id int64) {
	name, err := s.auth.usernameByID(id)
	if err != nil {
		writeJSON(w, 404, map[string]interface{}{"error": "用户不存在"})
		return
	}
	pass := randomPassword(14)
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	if _, err := s.db.SQL().Exec(`UPDATE users SET password_hash=?, must_change_password=1 WHERE id=?`,
		string(hash), id); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	// 重置密码后，该用户的所有登录态失效（安全要求）
	_, _ = s.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at=''`,
		time.Now().UTC().Format(time.RFC3339), id)

	s.auditReq(r, "auth.user.reset", name, map[string]interface{}{"id": id}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "username": name, "password": pass})
}

// toggleUserDisabled 停用 / 启用账号。
func (s *Server) toggleUserDisabled(w http.ResponseWriter, r *http.Request, id int64) {
	var body struct {
		Disabled bool `json:"disabled"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	name, err := s.auth.usernameByID(id)
	if err != nil {
		writeJSON(w, 404, map[string]interface{}{"error": "用户不存在"})
		return
	}
	// 不能停用自己
	if cur := s.auth.currentUserName(r); cur == name {
		writeJSON(w, 400, map[string]interface{}{"error": "不能停用当前登录的账号"})
		return
	}
	// 不能停用最后一个可用账号
	if body.Disabled {
		var n int
		_ = s.db.SQL().QueryRow(`SELECT COUNT(*) FROM users WHERE disabled=0`).Scan(&n)
		if n <= 1 {
			writeJSON(w, 400, map[string]interface{}{"error": "至少需要保留一个可用账号"})
			return
		}
	}
	val := 0
	if body.Disabled {
		val = 1
	}
	if _, err := s.db.SQL().Exec(`UPDATE users SET disabled=? WHERE id=?`, val, id); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	if body.Disabled {
		_, _ = s.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at=''`,
			time.Now().UTC().Format(time.RFC3339), id)
	}
	s.auditReq(r, "auth.user.disable", name, map[string]interface{}{"disabled": body.Disabled}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "disabled": body.Disabled})
}

// deleteUser 删除账号。
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, id int64) {
	name, err := s.auth.usernameByID(id)
	if err != nil {
		writeJSON(w, 404, map[string]interface{}{"error": "用户不存在"})
		return
	}
	if cur := s.auth.currentUserName(r); cur == name {
		writeJSON(w, 400, map[string]interface{}{"error": "不能删除当前登录的账号"})
		return
	}
	var n int
	_ = s.db.SQL().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	if n <= 1 {
		writeJSON(w, 400, map[string]interface{}{"error": "至少需要保留一个账号"})
		return
	}
	if _, err := s.db.SQL().Exec(`DELETE FROM users WHERE id=?`, id); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	_, _ = s.db.SQL().Exec(`DELETE FROM recovery_codes WHERE user_id=?`, id)
	_, _ = s.db.SQL().Exec(`DELETE FROM auth_sessions WHERE user_id=?`, id)
	s.auditReq(r, "auth.user.delete", name, map[string]interface{}{"id": id}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

// validUsername 校验用户名格式（3-32 位，字母数字下划线点短横线）。
func validUsername(s string) bool {
	if len(s) < 3 || len(s) > 32 {
		return false
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}
