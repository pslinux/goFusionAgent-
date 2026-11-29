package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// /api/config 的数组字段必须序列化为 []，不能是 null：
// 前端 store 会直接 state.config.tree.filter(...)，null 会抛 TypeError。
func TestPublicConfigArraysNeverNull(t *testing.T) {
	cfg := &config.Config{} // 全零值：Tree/Agents 均为 nil
	out := publicConfig(cfg)

	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, `"tree":null`) {
		t.Errorf("tree serialized as null: %s", s)
	}
	if strings.Contains(s, `"agents":null`) {
		t.Errorf("agents serialized as null: %s", s)
	}
	if !strings.Contains(s, `"tree":[]`) {
		t.Errorf("tree should be empty array: %s", s)
	}
	if !strings.Contains(s, `"agents":[]`) {
		t.Errorf("agents should be empty array: %s", s)
	}

	// providers 也应是非 null 数组
	if strings.Contains(s, `"providers":null`) {
		t.Errorf("providers serialized as null: %s", s)
	}
}

// 通过真实路由验证 GET /api/config 的响应形状
func TestHandleConfigReturnsArrays(t *testing.T) {
	srv, st := newTestServer(t, nil)
	cfg := st.Get()
	cfg.Tree = nil
	if err := st.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	srv.handleConfig(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["tree"] == nil {
		t.Fatal("tree is null in API response; frontend .filter would crash")
	}
	if _, ok := body["tree"].([]interface{}); !ok {
		t.Fatalf("tree is not an array: %T", body["tree"])
	}
}
