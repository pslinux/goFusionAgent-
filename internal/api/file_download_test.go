package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 「另存为」（GET /api/file/download）的契约测试。
//
// 为什么单独一个测试文件：矩阵里引用了 `TestFileDownloadDisposition`，
// 但之前只写了实现没写断言——这正是「文档说有、代码里没有」的典型漏项。
// 这一层的失败方式很具体：文件名乱码、被浏览器当 HTML 渲染、越权可下载。

func TestFileDownloadDisposition(t *testing.T) {
	mux, dir := fileTestServer(t)
	// 中文名 + 空格：这两点最容易在 Content-Disposition 上出错
	name := "报告 2026.md"
	p := filepath.Join(dir, name)
	body := []byte("# 标题\n\n正文\n")
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}

	rec := doReq(mux, "GET", "/api/file/download?path="+urlQueryEscape(p), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	h := rec.Header()

	// 1) 必须是 attachment：否则浏览器可能直接渲染 HTML（预览面板就成了同源渲染面）
	cd := h.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") {
		t.Errorf("Content-Disposition 必须以 attachment 开头，实际 %q", cd)
	}
	// 2) 必须带 RFC5987 的 filename*，中文名才不乱码
	if !strings.Contains(cd, "filename*=UTF-8''") {
		t.Errorf("缺少 RFC5987 filename*，中文名会乱码：%q", cd)
	}
	// 3) 必须有纯 ASCII 兜底（老客户端只认这个）
	if !strings.Contains(cd, "filename=") {
		t.Errorf("缺少 ASCII 兜底 filename：%q", cd)
	}
	// 4) nosniff：防止按内容嗅探类型
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options=%q，期望 nosniff", got)
	}
	// 5) 不缓存
	if got := h.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("Cache-Control=%q，期望含 no-store", got)
	}
	// 6) 内容原样
	if rec.Body.String() != string(body) {
		t.Errorf("下载内容与磁盘不一致：%q", rec.Body.String())
	}
}

// 目录不能当文件下载（避免把整个目录树打成压缩流或报奇怪的 500）。
func TestFileDownloadRejectsDir(t *testing.T) {
	mux, dir := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/download?path="+urlQueryEscape(dir), nil)
	if rec.Code != 404 {
		t.Fatalf("目录应 404，实际 %d（%s）", rec.Code, rec.Body.String())
	}
}

// 越权路径不得下载：download 会返回**完整字节**，比 preview 更敏感。
func TestFileDownloadRejectsOutsideRoots(t *testing.T) {
	mux, _ := fileTestServer(t)
	outside := filepath.Join(t.TempDir(), "blocked.txt")
	// 内容标记要与文件名无关：否则「错误信息里带了路径」会被误判成「泄露了内容」
	// （实测踩过：文件名叫 secret.txt 时，错误文案里的路径也含 "secret"）。
	const marker = "CONTENT-LEAK-MARKER-7f3a"
	if err := os.WriteFile(outside, []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/download?path="+urlQueryEscape(outside), nil)
	if rec.Code != 403 {
		t.Fatalf("越权路径应 403，实际 %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), marker) {
		t.Error("越权请求不得泄露文件内容")
	}
}

// 缺 path 要 403/400 且错误可读。
func TestFileDownloadMissingPath(t *testing.T) {
	mux, _ := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/download", nil)
	if rec.Code != 403 && rec.Code != 400 {
		t.Fatalf("缺 path 应 400/403，实际 %d", rec.Code)
	}
}

// 只接受 GET：POST 不能触发下载（避免被当作「写」接口误用）。
func TestFileDownloadMethodNotAllowed(t *testing.T) {
	mux, dir := fileTestServer(t)
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "POST", "/api/file/download?path="+urlQueryEscape(p), nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 应 405，实际 %d", rec.Code)
	}
}

// asciiFallback 把非 ASCII 换成下划线；全中文名要退化为 "download"
// （否则 filename= 会是空串，部分客户端会拒绝保存）。
func TestAsciiFallback(t *testing.T) {
	cases := map[string]string{
		"report.md": "report.md",
		"报告.md":    "__.md",
		"报告":       "download",
		"":         "download",
		"a 报告 b.txt": "a __ b.txt",
	}
	for in, want := range cases {
		if got := asciiFallback(in); got != want {
			t.Errorf("asciiFallback(%q)=%q，期望 %q", in, got, want)
		}
	}
}