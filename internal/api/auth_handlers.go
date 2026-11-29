package api

import (
	"net/http"
	"strings"
	"time"
)

// handleLogin 处理账号密码 + 可选动态码登录。
// POST /api/auth/login {username, password, totp?, recovery?}
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.auth.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用，无法登录"})
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTP     string `json:"totp"`
		Recovery string `json:"recovery"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || body.Password == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "请输入用户名和密码"})
		return
	}

	if locked, wait := s.auth.locked(body.Username, r); locked {
		s.auditReq(r, "auth.login", body.Username, map[string]interface{}{"reason": "locked"}, "fail", 0)
		writeJSON(w, 429, map[string]interface{}{
			"error":       "登录失败次数过多，请稍后再试",
			"retryAfterS": int(wait.Seconds()) + 1,
		})
		return
	}

	userID, err := s.auth.verifyPassword(body.Username, body.Password)
	if err != nil {
		s.auth.fail(body.Username, r)
		s.auditReq(r, "auth.login", body.Username, map[string]interface{}{"reason": "bad_credentials"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": err.Error()})
		return
	}

	// 已绑定动态码时必须校验；或用恢复码代替
	var secret string
	_ = s.auth.db.SQL().QueryRow(`SELECT totp_secret FROM users WHERE id=?`, userID).Scan(&secret)
	if secret != "" {
		ok := false
		if body.Recovery != "" {
			ok = s.auth.useRecoveryCode(userID, body.Recovery)
		} else if body.TOTP != "" {
			ok = verifyTOTP(secret, body.TOTP)
		}
		if !ok {
			s.auth.fail(body.Username, r)
			s.auditReq(r, "auth.login", body.Username, map[string]interface{}{"reason": "bad_totp"}, "fail", 0)
			writeJSON(w, 401, map[string]interface{}{"error": "动态码不正确", "needTotp": true})
			return
		}
	} else if s.store.Get().Auth.TOTPRequired {
		s.auditReq(r, "auth.login", body.Username, map[string]interface{}{"reason": "totp_not_bound"}, "fail", 0)
		writeJSON(w, 403, map[string]interface{}{"error": "该账号未绑定动态码，无法登录", "needBind": true})
		return
	}

	tok, exp, err := s.auth.issueSession(userID, r)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": "创建登录态失败: " + err.Error()})
		return
	}
	s.auth.resetFail(body.Username, r)
	_, _ = s.auth.db.SQL().Exec(`UPDATE users SET last_login_at=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339), userID)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    tok,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	s.auditReq(r, "auth.login", body.Username, map[string]interface{}{"expires": exp.Format(time.RFC3339)}, "ok", 0)

	// 记录登录来源 IP，便于「登录设备」页展示
	_, _ = s.auth.db.SQL().Exec(`UPDATE users SET last_login_ip=? WHERE id=?`, clientIP(r), userID)

	// 首次登录 / 管理员重置后需要强制改密
	var mustChange int
	_ = s.auth.db.SQL().QueryRow(`SELECT COALESCE(must_change_password,0) FROM users WHERE id=?`, userID).Scan(&mustChange)

	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "username": body.Username,
		"expiresAt": exp.Format(time.RFC3339), "token": tok,
		"mustChangePassword": mustChange != 0,
	})
}

// handleLogout 注销当前会话。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	name := s.auth.currentUserName(r)
	s.auth.revokeSession(r)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	s.auditReq(r, "auth.logout", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

// handleMe 返回当前登录状态与是否需要登录，前端据此决定是否渲染登录页。
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	out := map[string]interface{}{
		"authEnabled":  cfg.Auth.Enabled,
		"localBypass":  cfg.Auth.LocalBypass,
		"totpRequired": cfg.Auth.TOTPRequired,
		"issuer":       cfg.Auth.Issuer,
	}
	if s.auth.db == nil {
		out["loggedIn"] = false
		out["db"] = false
		writeJSON(w, 200, out)
		return
	}
	out["db"] = true
	// 首次使用提示：仅当唯一账号仍带「必须改密」标记（即从未登录改过密码）时提示默认凭据。
	// 已改过密码就不再提示，避免泄露「默认密码仍可用」的错觉。
	if s.db != nil {
		var n, mustChange int
		_ = s.db.SQL().QueryRow(`SELECT COUNT(*), COALESCE(SUM(must_change_password),0) FROM users`).Scan(&n, &mustChange)
		if n == 1 && mustChange == 1 {
			out["defaultCredentialHint"] = true
		}
	}
	// 统一解析「这次请求真正代表的账号」：
	// 有会话就用会话账号；免登录时退回首个可用账号（而不是笼统的 local），
	// 否则前端拿到的是 local 的假状态，绑定向导/改密都会打到别人的账号上。
	if !s.auth.requireAuth(r) {
		out["loggedIn"] = true
		out["local"] = true
		if sess, err := s.auth.sessionUser(r); err == nil && sess != "" {
			out["username"] = sess
			out["loggedInAsSession"] = true
			for k, v := range s.meExtra(sess) {
				out[k] = v
			}
		} else {
			// 没有会话：以首个可用账号作为「本机操作者」
			var name string
			err := s.auth.db.SQL().QueryRow(`SELECT username FROM users WHERE disabled=0 ORDER BY id LIMIT 1`).Scan(&name)
			if err == nil {
				out["username"] = name
				for k, v := range s.meExtra(name) {
					out[k] = v
				}
			} else {
				out["username"] = "local"
			}
		}
		writeJSON(w, 200, out)
		return
	}
	name, err := s.auth.sessionUser(r)
	if err != nil {
		out["loggedIn"] = false
		writeJSON(w, 200, out)
		return
	}
	out["loggedIn"] = true
	out["username"] = name
	// 标记为「通过真实会话登录」，与免登录模式区分（前端据此显示退出按钮）
	out["loggedInAsSession"] = true
	// 附加：动态码是否已绑定、是否需要强制改密、显示名
	for k, v := range s.meExtra(name) {
		out[k] = v
	}
	writeJSON(w, 200, out)
}

// handleTOTPSetup 生成新密钥并返回 otpauth 链接（尚未绑定，需 verify 才生效）。
func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if s.auth.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	name := s.auth.currentUserName(r)
	if name == "" {
		writeJSON(w, 401, map[string]interface{}{"error": "未登录"})
		return
	}
	// 免登录模式下操作者是 local，实际账号取管理员；动态码要绑到真实账号上
	if _, err := s.auth.actorUserID(name); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	cfg := s.store.Get()
	secret := newTOTPSecret()
	if secret == "" {
		writeJSON(w, 500, map[string]interface{}{"error": "生成密钥失败"})
		return
	}
	// 暂存到 settings（key 含操作者），verify 成功后才写入 users.totp_secret
	_ = s.db.SetSetting("totp_pending:"+name, secret)
	url := otpauthURL(cfg.Auth.Issuer, name, secret)
	codes := newRecoveryCodes(10)
	// 恢复码同样先暂存，绑定成功时一并落库
	_ = s.db.SetSetting("recovery_pending:"+name, strings.Join(codes, ","))

	s.auditReq(r, "auth.totp.setup", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{
		"secret":        secret,
		"otpauthUrl":    url,
		"issuer":        cfg.Auth.Issuer,
		"account":       name,
		"digits":        totpDigits,
		"period":        totpPeriod,
		"algorithm":     "SHA1",
		"recoveryCodes": codes,
	})
}

// handleTOTPVerify 校验动态码并完成绑定。
func (s *Server) handleTOTPVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.auth.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	if name == "" {
		writeJSON(w, 401, map[string]interface{}{"error": "未登录"})
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
		return
	}
	secret, ok := s.db.GetSetting("totp_pending:" + name)
	if !ok || secret == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "请先点击「生成二维码」"})
		return
	}
	if !verifyTOTP(secret, body.Code) {
		s.auditReq(r, "auth.totp.verify", name, map[string]interface{}{"reason": "bad_code"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "动态码不正确或已过期，请重试"})
		return
	}
	uid, err := s.auth.actorUserID(name)
	if err != nil {
		writeJSON(w, 404, map[string]interface{}{"error": err.Error()})
		return
	}
	if _, err := s.auth.db.SQL().Exec(`UPDATE users SET totp_secret=?, totp_bound_at=? WHERE id=?`,
		secret, time.Now().UTC().Format(time.RFC3339), uid); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	if raw, ok := s.db.GetSetting("recovery_pending:" + name); ok && raw != "" {
		_ = s.auth.saveRecoveryCodes(uid, strings.Split(raw, ","))
		_ = s.db.SetSetting("recovery_pending:"+name, "")
	}
	_ = s.db.SetSetting("totp_pending:"+name, "")

	s.auditReq(r, "auth.totp.verify", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "bound": true})
}

// handleTOTPDisable 解绑动态码（需当前密码）。
func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.auth.db == nil {
		writeJSON(w, 503, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	name := s.auth.currentUserName(r)
	if name == "" {
		writeJSON(w, 401, map[string]interface{}{"error": "未登录"})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	_ = decodeBody(r, &body)
	uid, uidErr := s.auth.actorUserID(name)
	if uidErr != nil {
		writeJSON(w, 400, map[string]interface{}{"error": uidErr.Error()})
		return
	}
	// 校验密码时用真实账号名（免登录模式下 name 是 local）
	loginName, _ := s.auth.usernameByID(uid)
	if _, err := s.auth.verifyPassword(loginName, body.Password); err != nil {
		s.auditReq(r, "auth.totp.disable", name, map[string]interface{}{"reason": "bad_password"}, "fail", 0)
		writeJSON(w, 401, map[string]interface{}{"error": "密码不正确"})
		return
	}
	_, _ = s.auth.db.SQL().Exec(`UPDATE users SET totp_secret='', totp_bound_at='' WHERE id=?`, uid)
	_, _ = s.auth.db.SQL().Exec(`DELETE FROM recovery_codes WHERE user_id=?`, uid)

	s.auditReq(r, "auth.totp.disable", name, nil, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "bound": false})
}

// 注意：修改密码已由 auth_extra.go 的 handlePasswordChangeSelf 实现
// （它会同时清除 must_change_password 标记）。

// handleAuthSettings 读取/更新认证相关开关。
func (s *Server) handleAuthSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.store.Get()
		writeJSON(w, 200, map[string]interface{}{
			"enabled":      cfg.Auth.Enabled,
			"localBypass":  cfg.Auth.LocalBypass,
			"sessionHours": cfg.Auth.SessionHours,
			"totpRequired": cfg.Auth.TOTPRequired,
			"issuer":       cfg.Auth.Issuer,
		})
	case http.MethodPost, http.MethodPut:
		var body struct {
			Enabled      *bool   `json:"enabled"`
			LocalBypass  *bool   `json:"localBypass"`
			SessionHours *int    `json:"sessionHours"`
			TOTPRequired *bool   `json:"totpRequired"`
			Issuer       *string `json:"issuer"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": "请求体解析失败"})
			return
		}
		cfg := s.store.Get()
		if body.Enabled != nil {
			cfg.Auth.Enabled = *body.Enabled
		}
		if body.LocalBypass != nil {
			cfg.Auth.LocalBypass = *body.LocalBypass
		}
		if body.SessionHours != nil && *body.SessionHours > 0 {
			cfg.Auth.SessionHours = *body.SessionHours
		}
		if body.TOTPRequired != nil {
			cfg.Auth.TOTPRequired = *body.TOTPRequired
		}
		if body.Issuer != nil && strings.TrimSpace(*body.Issuer) != "" {
			cfg.Auth.Issuer = strings.TrimSpace(*body.Issuer)
		}
		if err := s.store.Save(); err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		s.auditReq(r, "auth.settings.update", "", map[string]interface{}{
			"enabled": cfg.Auth.Enabled, "localBypass": cfg.Auth.LocalBypass,
			"totpRequired": cfg.Auth.TOTPRequired, "sessionHours": cfg.Auth.SessionHours,
		}, "ok", 0)
		writeJSON(w, 200, map[string]interface{}{"ok": true, "auth": cfg.Auth})
	default:
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
	}
}

// handleVersion 返回版本与构建信息。
func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]interface{}{
		"version":   s.version,
		"commit":    s.commit,
		"startedAt": s.startedAt.Format(time.RFC3339),
		"uptimeS":   int(time.Since(s.startedAt).Seconds()),
		"go":        goVersion(),
	})
}

// handleReady 就绪检查：DB、配置、导出目录等。
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	checks := map[string]interface{}{}
	ok := true
	if s.db == nil {
		checks["db"] = map[string]interface{}{"ok": false, "reason": "未启用"}
		ok = false
	} else {
		var n int
		err := s.db.SQL().QueryRow(`SELECT 1`).Scan(&n)
		checks["db"] = map[string]interface{}{"ok": err == nil, "schemaVersion": s.db.SchemaVersion(), "path": s.db.Path()}
		if err != nil {
			ok = false
		}
	}
	cfg := s.store.Get()
	checks["agents"] = map[string]interface{}{"ok": len(cfg.Agents) > 0, "count": len(cfg.Agents)}
	checks["gateway"] = map[string]interface{}{"ok": true, "localUrl": cfg.Gateway.LocalURL}
	if !ok {
		writeJSON(w, 503, map[string]interface{}{"ready": false, "checks": checks})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"ready": true, "checks": checks})
}
