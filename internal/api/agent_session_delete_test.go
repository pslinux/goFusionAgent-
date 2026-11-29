package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// doJSON 是对测试服务器的简易 JSON 请求封装。
func doJSON(t *testing.T, mux http.Handler, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf.Write(b)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// 批量删除：三条删两条，剩下的那条必须还在；响应要如实报告 missing/failed。
func TestAgentSessionBatchDelete(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		code, created := doJSON(t, mux, http.MethodPost, "/api/agent/sessions",
			map[string]any{"dir": dir, "title": fmt.Sprintf("会话%d", i)})
		if code != 200 {
			t.Fatalf("创建失败: %d %+v", code, created)
		}
		ids = append(ids, fmt.Sprint(created["sessionId"]))
	}

	code, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions",
		map[string]any{"ids": []string{ids[0], ids[1]}})
	if code != 200 {
		t.Fatalf("批量删除失败: %d %+v", code, res)
	}
	if fmt.Sprint(res["count"]) != "2" {
		t.Fatalf("应删除 2 条，实际 %+v", res["count"])
	}
	if got := len(res["deleted"].([]any)); got != 2 {
		t.Fatalf("deleted 列表应为 2 条: %+v", res["deleted"])
	}

	// 未删的那条仍然可读
	if code, _ := doJSON(t, mux, http.MethodGet, "/api/agent/sessions/"+ids[2], nil); code != 200 {
		t.Fatalf("未选中的会话不应被删，status=%d", code)
	}
	// 已删的两条详情应为 404
	for _, id := range ids[:2] {
		if code, _ := doJSON(t, mux, http.MethodGet, "/api/agent/sessions/"+id, nil); code != 404 {
			t.Fatalf("已删除会话应 404，%s → %d", id, code)
		}
	}
}

// 幂等：重复删除同一条应报告 missing，而不是 500。
func TestAgentSessionBatchDeleteIdempotent(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	_, created := doJSON(t, mux, http.MethodPost, "/api/agent/sessions", map[string]any{"dir": t.TempDir()})
	id := fmt.Sprint(created["sessionId"])

	if code, _ := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions", map[string]any{"ids": []string{id}}); code != 200 {
		t.Fatalf("首次删除应 200，实际 %d", code)
	}
	code, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions", map[string]any{"ids": []string{id}})
	if code != 200 {
		t.Fatalf("重复删除应 200（幂等），实际 %d %+v", code, res)
	}
	if got := len(res["missing"].([]any)); got != 1 {
		t.Fatalf("应报告 1 条 missing，实际 %+v", res["missing"])
	}
	if got := len(res["deleted"].([]any)); got != 0 {
		t.Fatalf("重复删除不应再计入 deleted: %+v", res["deleted"])
	}
}

// 空 ids 必须给出明确 400，而不是静默成功（否则前端按钮「点了没反应」）。
func TestAgentSessionBatchDeleteRejectsEmpty(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	code, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions", map[string]any{"ids": []string{}})
	if code != 400 {
		t.Fatalf("空 ids 应 400，实际 %d %+v", code, res)
	}
	if res["error"] == nil {
		t.Fatal("应带 error 文案，便于前端提示")
	}
}

// 路径穿越防御：ID 会被拼进文件路径，绝不能允许 ../ 之类。
func TestAgentSessionDeleteRejectsPathTraversal(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	code, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions",
		map[string]any{"ids": []string{"../config"}})
	if code != 200 {
		t.Fatalf("请求本身应被处理: %d %+v", code, res)
	}
	failed, _ := res["failed"].(map[string]any)
	if len(failed) == 0 {
		t.Fatalf("应把非法 ID 计入 failed: %+v", res)
	}
	if res["ok"] != false {
		t.Fatalf("有失败项时 ok 应为 false: %+v", res)
	}
}
