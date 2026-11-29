package agentcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// startStubMCPHTTP 起一个最小的 MCP over HTTP 服务（JSON-RPC 2.0）。
//
// 只实现握手与工具调用所需的四个方法：initialize、notifications/initialized、
// tools/list、tools/call。这样测试不依赖任何外部服务，也不会因为网络波动而假失败。
func startStubMCPHTTP(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "bad json", 400)
			return
		}
		// 通知没有 id：按 MCP 规范回 202 即可
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "sess-1")
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{},
				"serverInfo":      map[string]any{"name": "stub", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{{
					"name": "echo", "description": "回声",
					"inputSchema": map[string]any{"type": "object"},
				}},
			}
		case "tools/call":
			b, _ := json.Marshal(msg.Params.Arguments)
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": "ECHO:" + string(b)}},
			}
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": msg.ID,
				"error": map[string]any{"code": -32601, "message": "method not found: " + msg.Method},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp"
}