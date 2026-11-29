package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 错误提示必须「可行动」：用户看完知道下一步做什么。
// 只写 "The system cannot find the file specified." 等于没说。
func TestErrorMessagesAreActionable(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	cases := []struct {
		name    string
		method  string
		path    string
		body    any
		status  int
		mustHas []string
	}{
		{
			name: "目录不存在", method: "GET",
			path:    "/api/tree?dir=" + urlQueryEscape("D:/definitely-no-such-dir-xyz"),
			status:  400,
			mustHas: []string{"目录不存在", "重新选择"},
		},
		{
			name: "用不存在的目录建会话", method: "POST",
			path:    "/api/agent/sessions",
			body:    map[string]any{"dir": "D:/definitely-no-such-dir-xyz"},
			status:  400,
			mustHas: []string{"工作目录", "不存在"},
		},
		{
			name: "mkd 父目录缺失", method: "POST",
			path: "/api/fs/mkdir", body: map[string]any{"path": "D:/no-parent-xyz/child"},
			status:  400,
			mustHas: []string{"父目录不存在"},
		},
		{
			name: "会话不存在", method: "GET",
			path: "/api/agent/sessions/nope-nope", status: 404,
			mustHas: []string{"会话不存在"},
		},
		{
			name: "预览不存在的文件", method: "GET",
			path: "/api/file/preview?path=" + urlQueryEscape("/no/such/file-xyz.md"), status: 404,
			mustHas: []string{"文件不存在"},
		},
		{
			name: "预览目录当文件", method: "GET",
			// 用当前工作目录（一定在授权根里），验证「目录不能当文件预览」
			path: "/api/file/preview?path=" + urlQueryEscape("."), status: 400,
			mustHas: []string{"目录"},
		},
		{
			name: "空 prompt", method: "POST",
			path: "/api/agent/chat", body: map[string]any{"prompt": "  "},
			status:  400,
			mustHas: []string{"prompt"},
		},
	}
	for _, c := range cases {
		rec := doReq(mux, c.method, c.path, c.body)
		if rec.Code != c.status {
			t.Errorf("%s：status=%d，期望 %d（body=%s）", c.name, rec.Code, c.status, rec.Body.String())
			continue
		}
		body := decodeMap(rec.Body.Bytes())
		msg, _ := body["error"].(string)
		if msg == "" {
			t.Errorf("%s：缺少 error 文案", c.name)
			continue
		}
		for _, want := range c.mustHas {
			if !strings.Contains(msg, want) {
				t.Errorf("%s：文案缺少「%s」——实际 %q", c.name, want, msg)
			}
		}
		// 提示里不该只有 Go 的英文系统错误
		if strings.HasPrefix(msg, "open ") || strings.Contains(msg, "The system cannot find") &&
			!strings.Contains(msg, "不存在") {
			t.Errorf("%s：疑似直接暴露系统错误：%q", c.name, msg)
		}
	}
}

// 被收敛的参数必须如实告知，不能静默改值。
func TestInspectorSettingsReportsClamping(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10, Notify: false}
	})
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodPost, "/api/inspector/settings", map[string]any{
		"enabled": true, "intervalMinutes": -5, "lookbackMinutes": 99999,
		"agentId": "", "autoFix": false, "notify": false,
	})
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	warns, _ := body["warnings"].([]any)
	if len(warns) < 1 {
		t.Fatalf("应报告参数被调整，实际 %+v", body)
	}
	joined := ""
	for _, w := range warns {
		joined += w.(string) + " "
	}
	if !strings.Contains(joined, "巡检周期") {
		t.Errorf("应说明周期被调整，实际 %q", joined)
	}
	// 实际值必须落到合法范围
	ins := st.Get().Inspector
	if ins.IntervalMinutes < 1 || ins.IntervalMinutes > 1440 {
		t.Errorf("周期未收敛：%d", ins.IntervalMinutes)
	}
}

// 合法参数不应产生 warnings（避免「总是显示警告」导致用户忽略）。
func TestInspectorSettingsNoWarningWhenValid(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Inspector = config.Inspector{Enabled: true, IntervalMinutes: 10, Notify: false}
	})
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodPost, "/api/inspector/settings", map[string]any{
		"enabled": true, "intervalMinutes": 30, "lookbackMinutes": 30,
		"agentId": "", "autoFix": false, "notify": false,
	})
	body := decodeMap(rec.Body.Bytes())
	if w, ok := body["warnings"].([]any); ok && len(w) > 0 {
		t.Errorf("合法参数不应有 warnings：%v", w)
	}
}

var _ = httptest.NewRecorder
