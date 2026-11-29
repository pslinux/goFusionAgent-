package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fusionagent/internal/config"
)

// 文件预览接口的契约测试。
//
// 这一层的价值全在「边界」上：能不能读到不该读的文件、目录能不能当文件、
// 二进制会不会被当文本吐 1 MB 垃圾。解析本身在 internal/filereader 里单测。

// fileTestServer 造一个把 tmp 目录加入授权根的服务。
//
// 为什么不直接用 newTestServer：默认授权的根是进程工作目录 + 家目录，
// 用它测「越权拒绝」必须挑一个既不在工作目录也不在家目录的绝对路径，
// 这种断言在不同机器上会飘。直接把测试目录放进 config.tree 更稳。
func fileTestServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = append(c.Tree, config.TreeNode{Path: dir, AgentID: "__shell__", Agent: "Shell"})
	})
	// 打开「仅允许绑定目录」，把白名单收紧到这个测试目录，并让白名单只见它。
	//
	// 两个旋钮缺一不可：
	//   - RestrictToBindings：默认关闭（面板本来就能浏览任意路径），
	//     不打开的话「越权拒绝」根本不会触发；
	//   - rootsFn：默认白名单含家目录 / 工作目录，临时目录在 Windows 上
	//     恰好位于 %LOCALAPPDATA%，不收紧就会「越权路径其实合法」导致假通过。
	srv.rootsFn = func() []string { return []string{dir} }
	cfg := srv.store.Get()
	cfg.FilePreview.RestrictToBindings = true
	if err := srv.store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	mux := http.NewServeMux()
	srv.Routes(mux, "")
	return mux, dir
}

func TestFilePreviewText(t *testing.T) {
	mux, dir := fileTestServer(t)
	p := filepath.Join(dir, "note.md")
	if err := os.WriteFile(p, []byte("# 标题\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(p), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	if body["name"] != "note.md" {
		t.Errorf("name=%v，期望 note.md", body["name"])
	}
	res, _ := body["result"].(map[string]any)
	if res == nil {
		t.Fatalf("缺少 result：%s", rec.Body.String())
	}
	if res["kind"] != "markdown" {
		t.Errorf("kind=%v，期望 markdown", res["kind"])
	}
	if !strings.Contains(res["content"].(string), "正文") {
		t.Errorf("内容丢失：%v", res["content"])
	}
	if !strings.HasPrefix(body["rawUrl"].(string), "/api/file/raw?path=") {
		t.Errorf("rawUrl 应可由前端直接使用：%v", body["rawUrl"])
	}
}

// 越权路径必须被拒：这是「面板 ≠ 任意文件读取器」的唯一防线。
func TestFilePreviewRejectsOutsideRoots(t *testing.T) {
	mux, _ := fileTestServer(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(outside), nil)
	if rec.Code != 403 {
		t.Fatalf("status=%d，期望 403（body=%s）", rec.Code, rec.Body.String())
	}
	msg, _ := decodeMap(rec.Body.Bytes())["error"].(string)
	if !strings.Contains(msg, "不在面板可访问的目录内") {
		t.Errorf("错误文案应说明原因，实际 %q", msg)
	}
}

func TestFilePreviewMissingPath(t *testing.T) {
	mux, _ := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/preview", nil)
	if rec.Code != 403 && rec.Code != 400 {
		t.Fatalf("status=%d，期望 400/403", rec.Code)
	}
}

func TestFilePreviewNotFound(t *testing.T) {
	mux, dir := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(filepath.Join(dir, "nope.txt")), nil)
	if rec.Code != 404 {
		t.Fatalf("status=%d，期望 404（body=%s）", rec.Code, rec.Body.String())
	}
	if msg, _ := decodeMap(rec.Body.Bytes())["error"].(string); !strings.Contains(msg, "文件不存在") {
		t.Errorf("文案应可行动，实际 %q", msg)
	}
}

func TestFilePreviewDirRejected(t *testing.T) {
	mux, dir := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(dir), nil)
	if rec.Code != 400 {
		t.Fatalf("status=%d，期望 400", rec.Code)
	}
}

// 二进制应以 200 + kind=binary + 说明 返回，而不是 500 或一屏乱码。
func TestFilePreviewBinaryIsExplained(t *testing.T) {
	mux, dir := fileTestServer(t)
	p := filepath.Join(dir, "a.exe")
	if err := os.WriteFile(p, []byte{0x4D, 0x5A, 0, 0, 1}, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(p), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	res, _ := decodeMap(rec.Body.Bytes())["result"].(map[string]any)
	if res["kind"] != "binary" {
		t.Errorf("kind=%v，期望 binary", res["kind"])
	}
	if note, _ := res["note"].(string); !strings.Contains(note, "外部打开") {
		t.Errorf("note 应引导外部打开，实际 %q", note)
	}
}

func TestFileListOnlyReturnsFiles(t *testing.T) {
	mux, dir := fileTestServer(t)
	for _, n := range []string{"a.md", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/list?dir="+urlQueryEscape(dir), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	items, _ := body["items"].([]any)
	names := map[string]bool{}
	for _, it := range items {
		m := it.(map[string]any)
		names[m["name"].(string)] = true
		if m["isDir"] != nil {
			t.Errorf("文件项不该有 isDir 字段：%v", m)
		}
		if m["kind"] == "" || m["kind"] == nil {
			t.Errorf("文件项必须有 kind（前端靠它选渲染器）：%v", m)
		}
	}
	if !names["a.md"] || !names["b.txt"] {
		t.Errorf("缺少文件：%v", names)
	}
	if names["sub"] {
		t.Error("目录不该出现在文件列表里（目录由 /api/tree 提供）")
	}
	if names[".hidden"] {
		t.Error("隐藏文件默认不显示")
	}
	// all=1 时应当能看到隐藏文件
	rec = doReq(mux, "GET", "/api/file/list?dir="+urlQueryEscape(dir)+"&all=1", nil)
	body = decodeMap(rec.Body.Bytes())
	names = map[string]bool{}
	for _, it := range body["items"].([]any) {
		names[it.(map[string]any)["name"].(string)] = true
	}
	if !names[".hidden"] {
		t.Error("all=1 应包含隐藏文件")
	}
}

// raw 只服务图片白名单；其它类型必须 415，避免变成「下载任意文件」的通道。
func TestFileRawOnlyServesImages(t *testing.T) {
	mux, dir := fileTestServer(t)
	txt := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/raw?path="+urlQueryEscape(txt), nil)
	if rec.Code != 415 {
		t.Fatalf("文本经 raw 返回 %d，期望 415", rec.Code)
	}

	png := filepath.Join(dir, "a.png")
	// 1x1 PNG 头就够：这里只验证 Content-Type 与状态码，不解码像素
	if err := os.WriteFile(png, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(mux, "GET", "/api/file/raw?path="+urlQueryEscape(png), nil)
	if rec.Code != 200 {
		t.Fatalf("图片经 raw 返回 %d，期望 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type=%q，期望 image/png", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("必须带 nosniff（否则浏览器可能猜成 HTML）")
	}
}

// svg 是可执行文档（可内嵌 <script>），绝不能以 image/svg+xml 下发。
// 它能当源码看，但不能当图片渲染。
func TestFileRawRefusesSVG(t *testing.T) {
	mux, dir := fileTestServer(t)
	p := filepath.Join(dir, "x.svg")
	if err := os.WriteFile(p, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/raw?path="+urlQueryEscape(p), nil)
	if rec.Code == 200 {
		t.Fatal("svg 不该经 raw 直接下发（同源 XSS 面）")
	}
	// 但它作为源码应当可以预览
	rec = doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(p), nil)
	if rec.Code != 200 {
		t.Fatalf("svg 应可当源码预览，status=%d", rec.Code)
	}
	res := decodeMap(rec.Body.Bytes())["result"].(map[string]any)
	if res["kind"] != "code" {
		t.Errorf("svg 的 kind=%v，期望 code", res["kind"])
	}
}

func TestFileOpenRequiresAllowedPath(t *testing.T) {
	mux, _ := fileTestServer(t)
	outside := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "POST", "/api/file/open", map[string]any{"path": outside})
	if rec.Code != 403 {
		t.Fatalf("status=%d，期望 403（不能对任意路径执行 open）", rec.Code)
	}
}

func TestFileUnknownSubpath(t *testing.T) {
	mux, _ := fileTestServer(t)
	rec := doReq(mux, "GET", "/api/file/whatever", nil)
	if rec.Code != 404 {
		t.Fatalf("status=%d，期望 404", rec.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if !strings.Contains(body["error"].(string), "未知") {
		t.Errorf("错误文案应指明未知子路径，实际 %v", body["error"])
	}
}

// 目录穿越：path=../../ 之类的相对写法会被 Clean 归一。
// 默认模式下允许读任意路径，但绝不能因为"相对穿越"就读到不该读的东西之外的意外；
// 收紧模式下必须被拒。
func TestFilePreviewRejectsTraversal(t *testing.T) {
	mux, dir := fileTestServer(t)
	target := filepath.Join(dir, "..", "..", "escape.txt")
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(target), nil)
	// 可能 403（越权）或 404（上层不存在）；但绝不能 200
	if rec.Code == 200 {
		t.Fatal("相对穿越路径不该被放行")
	}
}

// 默认模式（RestrictToBindings=false）：不限制目录，但仍必须是普通文件。
//
// 这条断言对应一个真实回归：早期实现无条件收紧白名单，导致用户在目录树里
// 点「上级」到未绑定目录后，文件列表直接 403 —— 界面看起来是「功能坏了」。
// 面板本来就能浏览任意目录、执行任意命令，单独锁「读文件」不增加安全性。
func TestFilePreviewDefaultModeAllowsAnyDirectory(t *testing.T) {
	dir := t.TempDir()
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	p := filepath.Join(dir, "free.txt")
	if err := os.WriteFile(p, []byte("anywhere"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(p), nil)
	if rec.Code != 200 {
		t.Fatalf("默认模式应允许预览任意目录下的文件，status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 但目录仍然不能当文件预览
	rec = doReq(mux, "GET", "/api/file/preview?path="+urlQueryEscape(dir), nil)
	if rec.Code != 400 {
		t.Fatalf("目录当文件应 400，实际 %d", rec.Code)
	}
}