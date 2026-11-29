package api

import (
	"log"
	"net/http"
	"runtime/debug"
	"time"
)

// EnsureAdmin 在首次启动（无任何用户）时创建管理员账号，返回明文密码供启动日志打印。
func (s *Server) EnsureAdmin() (string, string) {
	if s.auth == nil {
		return "", ""
	}
	user, pass := s.auth.ensureAdmin()
	if user != "" {
		s.audit("auth.admin.bootstrap", map[string]interface{}{"username": user})
		return user, pass
	}
	// 已有账号：若 admin 仍是「初始状态」，把密码对齐到默认值
	if s.auth.syncDefaultAdminPassword() {
		s.audit("auth.admin.sync_default", map[string]interface{}{"username": "admin"})
		return "admin", DefaultAdminPassword
	}
	return "", ""
}

// AuthMiddleware 暴露登录校验中间件给 main 使用。
func (s *Server) AuthMiddleware(next http.Handler) http.Handler {
	return s.auth.Middleware(next)
}

// SecurityHeaders 统一加安全响应头。
// 前端使用了内联样式与 blob 下载，故 CSP 放开 style/blob；
// connect-src 含 ws: 以支持终端 WebSocket。
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		if !isAPIPath(r.URL.Path) {
			h.Set("Content-Security-Policy",
				"default-src 'self'; "+
					"script-src 'self'; "+
					"style-src 'self' 'unsafe-inline'; "+
					"img-src 'self' data: blob:; "+
					"font-src 'self' data:; "+
					"connect-src 'self' ws: wss: http://127.0.0.1:* http://localhost:*; "+
					"frame-ancestors 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

// isAPIPath 判断是否为 API 路径。
func isAPIPath(p string) bool {
	return len(p) >= 4 && p[:4] == "/api"
}

// RecoverMiddleware 捕获 handler panic，返回 500 而不是断开连接。
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic on %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				defer func() { _ = recover() }()
				writeJSON(w, 500, map[string]interface{}{"error": "服务器内部错误，请查看日志"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// statusRecorder 记录响应状态码，供请求日志使用。
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Flush 透传给底层，保证 SSE 流式输出不被缓冲。
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// RequestLogMiddleware 记录慢请求与失败请求（不记录终端 WebSocket 帧）。
func (s *Server) RequestLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Path) > 13 && r.URL.Path[:14] == "/api/terminal/" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		dur := time.Since(start)
		if rec.status >= 400 || dur > 2*time.Second {
			log.Printf("%s %s → %d (%s, %dB)", r.Method, r.URL.Path, rec.status, dur.Round(time.Millisecond), rec.bytes)
		}
	})
}
