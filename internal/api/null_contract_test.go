package api

import (
	"net/http"
	"testing"
)

// 「数组字段永不为 null」在本项目是一条硬契约：
// 前端大量使用 .length / .includes / v-for，null 会直接抛 TypeError。
// 这条测试覆盖本轮新增的三个接口（技能导入、技能列技能、巡检）。
func TestNewEndpointsArraysNeverNull(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	cases := []struct {
		name string
		path string
		body any
		keys []string
	}{
		{
			name: "技能导入（导入为空）",
			path: "/api/skills/import",
			body: map[string]any{"source": "dir:" + t.TempDir()},
			keys: []string{"imported", "skipped"},
		},
		{
			name: "技能列技能（空目录）",
			path: "/api/skills/import",
			body: map[string]any{"source": "dir:" + t.TempDir(), "list": true},
			keys: []string{"items"},
		},
	}

	for _, c := range cases {
		rec := doReq(mux, http.MethodPost, c.path, c.body)
		// 空目录会返回 400（没有 SKILL.md），此时也要保证没有 null 字段
		m := decodeMap(rec.Body.Bytes())
		for _, k := range c.keys {
			if v, ok := m[k]; ok && v == nil {
				t.Errorf("%s：字段 %s 为 null（应为 []）body=%s", c.name, k, rec.Body.String())
			}
		}
		if rec.Code == 400 {
			// 400 时只要求有可读 error
			if m["error"] == nil {
				t.Errorf("%s：400 应带 error 文案", c.name)
			}
		}
	}

	// 巡检：findings / history 不能为 null
	rec := doReq(mux, http.MethodPost, "/api/inspector/run", nil)
	run := decodeMap(rec.Body.Bytes())
	rep, _ := run["report"].(map[string]any)
	if rep == nil {
		t.Fatalf("巡检应返回 report: %s", rec.Body.String())
	}
	if rep["findings"] == nil {
		t.Error("巡检 findings 为 null（应为 []）")
	}
	rec = doReq(mux, http.MethodGet, "/api/inspector", nil)
	st := decodeMap(rec.Body.Bytes())
	if st["history"] == nil {
		t.Error("巡检 history 为 null（应为 []）")
	}
}
