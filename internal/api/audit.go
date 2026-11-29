package api

import (
	"net"
	"net/http"
	"strings"
	"time"

	"fusionagent/internal/db"
)

// auditActor 从请求里推断操作者标识。登录功能上线前统一用 local。
func auditActor(r *http.Request) string {
	if u := userFromContext(r); u != "" {
		return u
	}
	return "local"
}

// audit 记录一条审计日志。任何失败都静默忽略——审计不能影响主流程。
func (s *Server) audit(action string, detail map[string]interface{}) {
	s.auditReq(nil, action, "", detail, "ok", 0)
}

// auditReq 带请求上下文的审计（可记录 IP / UA / 结果）。
func (s *Server) auditReq(r *http.Request, action, target string, detail map[string]interface{}, result string, dur time.Duration) {
	if s.db == nil {
		return
	}
	e := db.AuditEntry{
		Action:     action,
		Target:     target,
		Result:     result,
		DurationMS: dur.Milliseconds(),
		TS:         time.Now().UTC().Format(time.RFC3339),
	}
	if detail != nil {
		e.Detail = jsonDetail(detail)
	}
	if r != nil {
		e.Actor = auditActor(r)
		e.IP = clientIP(r)
		e.UserAgent = truncate(r.UserAgent(), 300)
	} else {
		e.Actor = "local"
	}
	_ = s.db.InsertAudit(e)
}

// clientIP 取真实来源 IP（仅信任直连，不解析 X-Forwarded-For，避免被伪造）。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// isLoopback 判断请求是否来自本机回环地址。
func isLoopback(r *http.Request) bool {
	ip := clientIP(r)
	if ip == "" {
		return false
	}
	parsed := net.ParseIP(strings.Trim(ip, "[]"))
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
