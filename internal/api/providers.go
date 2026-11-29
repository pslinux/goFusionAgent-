package api

import (
	"encoding/json"
	"io"
	"net/http"
)

// handleProviderTest 对单个提供方做一次真实外呼自检
// POST /api/providers/test?id=xxx（id 也可放在请求体 {"id":"..."}）
func (s *Server) handleProviderTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		var body struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &body) == nil {
			id = body.ID
		}
	}
	if id == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少提供方 id"})
		return
	}
	result := s.gateway.SelfTest(id)
	status := http.StatusOK
	if ok, _ := result["ok"].(bool); !ok {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, result)
}
