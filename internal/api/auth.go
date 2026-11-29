package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"fusionagent/internal/db"
	"fusionagent/internal/store"
)

// authService 负责用户、登录态、动态码（RFC 6238 TOTP，兼容 Google Authenticator / 阿里云）。
type authService struct {
	store *store.Store
	db    *db.DB

	// 登录失败限流：按用户名+IP 计数
	mu       sync.Mutex
	failures map[string]*failCounter
}

type failCounter struct {
	n     int
	until time.Time
}

const (
	// 会话 cookie 名
	sessionCookie = "fa_session"
	// 动态码标准参数：30 秒一步、6 位、SHA1（与 Google / 阿里云一致）
	totpPeriod = 30
	totpDigits = 6
	// 连续失败上限与锁定时长
	maxLoginFail = 8
	lockDuration = 5 * time.Minute
)

// ctxKey 用于在 Context 中携带登录用户
type ctxKey string

const ctxUser ctxKey = "fa_user"

func newAuthService(st *store.Store, database *db.DB) *authService {
	return &authService{store: st, db: database, failures: map[string]*failCounter{}}
}

// userFromContext 返回当前登录用户名（未登录为空）。
func userFromContext(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v, ok := r.Context().Value(ctxUser).(string); ok {
		return v
	}
	return ""
}

// requireAuth 判断该请求是否需要登录：
//   - auth.enabled=false        → 不需要（默认，本机单用户）
//   - auth.localBypass 且来自本机 → 不需要（保证本机操作不被打断）
//   - 其余                      → 需要
func (a *authService) requireAuth(r *http.Request) bool {
	cfg := a.store.Get()
	if !cfg.Auth.Enabled {
		return false
	}
	if cfg.Auth.LocalBypass && isLoopback(r) {
		return false
	}
	return true
}

// publicPath 是可以免登录访问的路径（登录页、健康检查、静态资源）。
// 注意：/api/auth/ 下只有 login / me 是公开的；setup / verify / settings 等
// 需要登录态（或本机免登录注入的 local 身份），否则会拿不到当前用户。
func publicPath(p string) bool {
	switch p {
	case "/api/health", "/api/ready", "/api/version",
		"/api/auth/login", "/api/auth/me":
		return true
	}
	// 本地 CLI 拉取模型来源：没有浏览器 cookie，改由「回环地址 + 网关令牌」鉴权
	// （handler 内部校验，见 handleAgentBootstrap）。它只回传模型路由字段，
	// 不回传上游真 Key，因此放开登录校验不会扩大攻击面。
	if p == "/api/agent/bootstrap" {
		return true
	}
	if strings.HasPrefix(p, "/api/") {
		return false
	}
	return true // 前端静态资源
}

// Middleware 校验登录态并在 Context 中注入用户名。
func (a *authService) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.db == nil || publicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if !a.requireAuth(r) {
			// 本机免登录：以 local 身份放行
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxUser, "local")))
			return
		}
		name, err := a.sessionUser(r)
		if err != nil || name == "" {
			writeJSON(w, 401, map[string]interface{}{"error": "未登录或登录已过期", "needLogin": true})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxUser, name)))
	})
}

// sessionUser 校验 cookie / Bearer token，返回用户名。
func (a *authService) sessionUser(r *http.Request) (string, error) {
	if a.db == nil {
		return "", errors.New("db disabled")
	}
	tok := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		tok = c.Value
	}
	if tok == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			tok = strings.TrimPrefix(h, "Bearer ")
		}
	}
	if tok == "" {
		return "", errors.New("no token")
	}
	hash := hashToken(tok)
	var userID int64
	var expires string
	var revoked string
	err := a.db.SQL().QueryRow(`SELECT user_id, expires_at, revoked_at FROM auth_sessions WHERE token_hash=?`, hash).
		Scan(&userID, &expires, &revoked)
	if err != nil {
		return "", err
	}
	if revoked != "" {
		return "", errors.New("revoked")
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().After(exp) {
		return "", errors.New("expired")
	}
	var name string
	var disabled int
	if err := a.db.SQL().QueryRow(`SELECT username, disabled FROM users WHERE id=?`, userID).Scan(&name, &disabled); err != nil {
		return "", err
	}
	if disabled != 0 {
		return "", errors.New("disabled")
	}
	return name, nil
}

// hashToken 对会话令牌做 SHA-256（数据库只存哈希）。
func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// actorUserID 把「当前操作者」解析成数据库用户 ID。
// 本机免登录时操作者是 local，此时视为管理员账号（首个可用用户），
// 这样在免登录模式下也仍然可以绑定动态码、修改密码。
func (a *authService) actorUserID(name string) (int64, error) {
	if a.db == nil {
		return 0, errors.New("db disabled")
	}
	if name != "" && name != "local" {
		var id int64
		err := a.db.SQL().QueryRow(`SELECT id FROM users WHERE username=?`, name).Scan(&id)
		return id, err
	}
	var id int64
	if err := a.db.SQL().QueryRow(`SELECT id FROM users WHERE disabled=0 ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		return 0, errors.New("还没有可用账号，请先重启面板完成初始化")
	}
	return id, nil
}

// usernameByID 反查用户名（用于免登录模式下校验密码）。
func (a *authService) usernameByID(id int64) (string, error) {
	if a.db == nil {
		return "", errors.New("db disabled")
	}
	var name string
	err := a.db.SQL().QueryRow(`SELECT username FROM users WHERE id=?`, id).Scan(&name)
	return name, err
}

// currentUserName 返回「这次请求真正代表的账号」。
//   - 若带了有效登录态（cookie / Bearer），用该会话的账号；
//   - 否则退回中间件注入的身份（本机免登录模式下是 "local"）。
//
// 这个区分是必要的：免登录开启时，任何人从本机都能访问，但如果浏览器里
// 实际登录了某个账号，那么「强制改密」「我的设备」「改密码」都必须作用在
// 那个账号上，而不是笼统的 local（否则会出现「改了别人的密码」这类串号问题）。
func (a *authService) currentUserName(r *http.Request) string {
	if a.db != nil {
		if name, err := a.sessionUser(r); err == nil && name != "" {
			return name
		}
	}
	return userFromContext(r)
}

// DefaultAdminPassword 是首次初始化管理员的默认密码。
// 需求明确指定；为避免长期使用弱口令，该账号被标记为「首次登录必须改密」。
const DefaultAdminPassword = "Admin123"

// syncDefaultAdminPassword 在启动时把「仍是初始状态」的 admin 密码对齐到默认值。
//
// 背景：v2.0 首启时用的是随机密码，升级到「默认密码 Admin123」的版本后，
// 老库里 admin 还是随机密码，用户按默认密码登录会失败。
// 判定条件很严格，避免覆盖用户自己改过的密码：
//   - 只有一个账号，且用户名是 admin；
//   - 该账号从未登录过（last_login_at 为空），或仍带 must_change_password 标记。
//
// 若用户已登录并改过密码，last_login_at 非空且标记已清，这里不会动它。
func (a *authService) syncDefaultAdminPassword() bool {
	if a.db == nil {
		return false
	}
	var id int64
	var lastLogin string
	var mustChange int
	var n int
	if err := a.db.SQL().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 1 {
		return false
	}
	err := a.db.SQL().QueryRow(`SELECT id, COALESCE(last_login_at,''), COALESCE(must_change_password,0)
		FROM users WHERE username='admin'`).Scan(&id, &lastLogin, &mustChange)
	if err != nil {
		return false
	}
	// 已经登录过且改过密码 → 不动
	if lastLogin != "" && mustChange == 0 {
		return false
	}
	// 校验现有密码是否已是默认值，避免每次都重写
	var hash string
	_ = a.db.SQL().QueryRow(`SELECT password_hash FROM users WHERE id=?`, id).Scan(&hash)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(DefaultAdminPassword)) == nil {
		return false
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(DefaultAdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return false
	}
	_, err = a.db.SQL().Exec(`UPDATE users SET password_hash=?, must_change_password=1 WHERE id=?`,
		string(newHash), id)
	return err == nil
}

// ensureAdmin 首次启动且没有任何用户时，创建一个管理员账号。
// 默认密码由 DefaultAdminPassword 指定，并强制首次登录后修改。
// 返回 (用户名, 密码) 仅当本次创建。
func (a *authService) ensureAdmin() (user, pass string) {
	if a.db == nil {
		return "", ""
	}
	var n int
	if err := a.db.SQL().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return "", ""
	}
	if n > 0 {
		return "", ""
	}
	pass = DefaultAdminPassword
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		return "", ""
	}
	_, err = a.db.SQL().Exec(`INSERT INTO users(username, password_hash, display_name, created_at, must_change_password)
		VALUES(?,?,?,?,1)`,
		"admin", string(hash), "管理员", time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return "", ""
	}
	return "admin", pass
}

// verifyPassword 校验用户名密码，返回用户 ID。
func (a *authService) verifyPassword(user, pass string) (int64, error) {
	if a.db == nil {
		return 0, errors.New("db disabled")
	}
	var id int64
	var hash string
	var disabled int
	err := a.db.SQL().QueryRow(`SELECT id, password_hash, disabled FROM users WHERE username=?`, user).
		Scan(&id, &hash, &disabled)
	if err != nil {
		return 0, errors.New("用户名或密码不正确")
	}
	if disabled != 0 {
		return 0, errors.New("账号已停用")
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) != nil {
		return 0, errors.New("用户名或密码不正确")
	}
	return id, nil
}

// issueSession 创建登录态，返回明文令牌。
func (a *authService) issueSession(userID int64, r *http.Request) (string, time.Time, error) {
	cfg := a.store.Get()
	hours := cfg.Auth.SessionHours
	if hours <= 0 {
		hours = 72
	}
	tok := randomToken(32)
	exp := time.Now().Add(time.Duration(hours) * time.Hour)
	_, err := a.db.SQL().Exec(`INSERT INTO auth_sessions(token_hash, user_id, created_at, expires_at, ip, user_agent)
		VALUES(?,?,?,?,?,?)`,
		hashToken(tok), userID, time.Now().UTC().Format(time.RFC3339), exp.UTC().Format(time.RFC3339),
		clientIP(r), truncate(r.UserAgent(), 300))
	if err != nil {
		return "", exp, err
	}
	return tok, exp, nil
}

// revokeSession 让当前令牌失效。
func (a *authService) revokeSession(r *http.Request) {
	if a.db == nil {
		return
	}
	tok := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		tok = c.Value
	}
	if tok == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			tok = strings.TrimPrefix(h, "Bearer ")
		}
	}
	if tok == "" {
		return
	}
	_, _ = a.db.SQL().Exec(`UPDATE auth_sessions SET revoked_at=? WHERE token_hash=?`,
		time.Now().UTC().Format(time.RFC3339), hashToken(tok))
}

// ---- 限流 ----

func (a *authService) key(user string, r *http.Request) string {
	return user + "|" + clientIP(r)
}

func (a *authService) locked(user string, r *http.Request) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.failures[a.key(user, r)]
	if !ok {
		return false, 0
	}
	if time.Now().Before(f.until) {
		return true, time.Until(f.until)
	}
	return false, 0
}

func (a *authService) fail(user string, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	k := a.key(user, r)
	f, ok := a.failures[k]
	if !ok {
		f = &failCounter{}
		a.failures[k] = f
	}
	f.n++
	if f.n >= maxLoginFail {
		f.until = time.Now().Add(lockDuration)
		f.n = 0
	}
}

func (a *authService) resetFail(user string, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, a.key(user, r))
}

// ---- 随机数 ----

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// 极端情况下退化为时间戳（不应发生）
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// randomPassword 生成易读但强度足够的随机密码（去掉易混淆字符）。
func randomPassword(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "ChangeMe-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	out := make([]byte, n)
	for i := range b {
		out[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(out)
}

// ---- TOTP（RFC 6238）----

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret 生成 20 字节随机密钥的 base32 字符串。
func newTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return b32.EncodeToString(b)
}

// totpCode 计算指定时间步的 6 位动态码。
func totpCode(secret string, t time.Time) string {
	key, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
	if err != nil || len(key) == 0 {
		return ""
	}
	counter := uint64(t.Unix() / totpPeriod)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)

	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off]&0x7f) << 24) | (uint32(sum[off+1]) << 16) |
		(uint32(sum[off+2]) << 8) | uint32(sum[off+3])
	code := bin % uint32(pow10(totpDigits))
	return fmt.Sprintf("%0*d", totpDigits, code)
}

func pow10(n int) int {
	v := 1
	for i := 0; i < n; i++ {
		v *= 10
	}
	return v
}

// verifyTOTP 校验动态码，允许前后各一个时间步（±30 秒）的时钟漂移。
func verifyTOTP(secret, code string) bool {
	code = strings.TrimSpace(code)
	if secret == "" || len(code) != totpDigits {
		return false
	}
	now := time.Now()
	for _, delta := range []int{-1, 0, 1} {
		want := totpCode(secret, now.Add(time.Duration(delta*totpPeriod)*time.Second))
		if want == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// otpauthURL 生成验证器可扫的 otpauth:// 链接。
func otpauthURL(issuer, account, secret string) string {
	if issuer == "" {
		issuer = "goFusionAgent"
	}
	label := issuer + ":" + account
	return "otpauth://totp/" + pathEscape(label) +
		"?secret=" + secret +
		"&issuer=" + pathEscape(issuer) +
		fmt.Sprintf("&algorithm=SHA1&digits=%d&period=%d", totpDigits, totpPeriod)
}

// pathEscape 对 otpauth label 做最小转义（保留 : 便于阅读）。
func pathEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.', r == '~', r == ':':
			b.WriteRune(r)
		default:
			for _, by := range []byte(string(r)) {
				b.WriteString(fmt.Sprintf("%%%02X", by))
			}
		}
	}
	return b.String()
}

// ---- 恢复码 ----

// newRecoveryCodes 生成 n 个一次性恢复码（明文返回给用户，库里只存哈希）。
func newRecoveryCodes(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		raw := randomToken(5) // 10 个十六进制字符 = 40 bit
		out = append(out, raw[:5]+"-"+raw[5:])
	}
	return out
}

// saveRecoveryCodes 用新恢复码替换旧的全套。
func (a *authService) saveRecoveryCodes(userID int64, codes []string) error {
	tx, err := a.db.SQL().Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM recovery_codes WHERE user_id=?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, c := range codes {
		norm := strings.ToLower(strings.ReplaceAll(c, "-", ""))
		if _, err := tx.Exec(`INSERT INTO recovery_codes(user_id, code_hash) VALUES(?,?)`,
			userID, hashToken(norm)); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// useRecoveryCode 核销一个恢复码，成功返回 true。
func (a *authService) useRecoveryCode(userID int64, code string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if norm == "" {
		return false
	}
	res, err := a.db.SQL().Exec(`UPDATE recovery_codes SET used_at=? WHERE user_id=? AND code_hash=? AND used_at=''`,
		time.Now().UTC().Format(time.RFC3339), userID, hashToken(norm))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}
