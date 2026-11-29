package api

import "net/http"

// handleGatewayStats 返回网关累计调用统计。
// 排错时用来确认「某个 Agent 到底有没有真的走本面板网关」，
// 比只看 CLI 输出可靠（模型可能算错，但请求一定会计数）。
func (s *Server) handleGatewayStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	writeJSON(w, 200, s.gateway.Stats())
}
