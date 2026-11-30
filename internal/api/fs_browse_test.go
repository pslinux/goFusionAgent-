package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// newBrowseServer 起一个最小的 api.Server 用于只测 handler 的行为。
// 不引入 store/auth：browse 是纯文件系统读，没有任何依赖。
func newBrowseServer() *Server { return &Server{} }

func browseReq(t *testing.T, query string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	rec := httptest.NewRecorder()
	newBrowseServer().handleBrowse(rec, httptest.NewRequest(http.MethodGet, "/api/fs/browse"+query, nil))
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应答不是 JSON：%v（原文 %s）", err, rec.Body.String())
	}
	return rec, body
}

func browsePath(p string) string { return "?path=" + url.QueryEscape(p) }

// TestBrowseListsOnlyDirectories 钉住选择器的核心契约：
// 只要目录，且每个条目的 path 必须能直接拿去列下一层（前端双击进入就靠它）。
func TestBrowseListsOnlyDirectories(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"alpha", "beta", ".hidden"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, body := browseReq(t, browsePath(root))
	if rec.Code != 200 {
		t.Fatalf("状态码 = %d，期望 200（%s）", rec.Code, rec.Body.String())
	}
	entries, _ := body["entries"].([]interface{})
	names := make([]string, 0, len(entries))
	for _, raw := range entries {
		e := raw.(map[string]interface{})
		name := e["name"].(string)
		if name == "note.txt" {
			t.Fatalf("文件不该出现在目录选择器里：%v", names)
		}
		// 每条目的 path 必须是「本层 + 名字」，否则双击进入会列错层
		want := filepath.Join(root, name)
		if filepath.Clean(e["path"].(string)) != filepath.Clean(want) {
			t.Fatalf("条目 %s 的 path = %v，期望 %s", name, e["path"], want)
		}
		names = append(names, name)
	}
	// 隐藏目录要回传（Hidden 标记由前端决定是否显示），所以三个目录都在
	if len(names) != 3 {
		t.Fatalf("条目 = %v，期望 3 个目录", names)
	}
	if names[0] != ".hidden" || names[1] != "alpha" {
		t.Fatalf("未按名称排序：%v", names)
	}
	// Hidden 标记必须跟着名字走：否则前端「显示隐藏项」开关无从判断
	first := entries[0].(map[string]interface{})
	if first["hidden"] != true {
		t.Fatalf(".hidden 的 hidden 标记 = %v，期望 true", first["hidden"])
	}
}

// TestBrowseAncestorsRootFirst 面包屑必须「根在前、本层在后」且末项等于 path。
// 前端直接把它渲染成可点层级，顺序错了会出现「点上级反而进下级」。
func TestBrowseAncestorsRootFirst(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}

	_, body := browseReq(t, browsePath(child))
	anc, _ := body["ancestors"].([]interface{})
	if len(anc) < 3 {
		t.Fatalf("祖先链 = %d 级，期望至少 3（根 → a → a/b）", len(anc))
	}
	last := anc[len(anc)-1].(map[string]interface{})["path"].(string)
	if filepath.Clean(last) != filepath.Clean(child) {
		t.Fatalf("祖先链末项 = %s，期望 %s", last, child)
	}
	first := anc[0].(map[string]interface{})["path"].(string)
	if filepath.Dir(first) != first {
		t.Fatalf("祖先链首项 = %s，期望是文件系统根（Dir(p)==p）", first)
	}
	// 每一级的 name 都不能为空，否则面包屑里会出现空白可点区域
	for i, raw := range anc {
		if name, _ := raw.(map[string]interface{})["name"].(string); name == "" {
			t.Fatalf("第 %d 级祖先 name 为空：%v", i, raw)
		}
	}
}

// TestBrowseRejectsRelativePath 相对路径必须拒绝。
// 一旦在这里 resolve，路径会被悄悄挪到进程当前目录下——用户以为选了 D 盘，
// 实际拿到的是服务所在的盘，这种「帮我猜」的容错比报错危险得多。
func TestBrowseRejectsRelativePath(t *testing.T) {
	for _, p := range []string{"coding", "./docs", "..", `foo\bar`} {
		rec, body := browseReq(t, browsePath(p))
		if rec.Code != 400 {
			t.Fatalf("相对路径 %q 状态码 = %d，期望 400", p, rec.Code)
		}
		if _, ok := body["error"]; !ok {
			t.Fatalf("相对路径 %q 缺少 error 字段：%v", p, body)
		}
	}
}

// TestBrowseRejectsRootedButDriveLessOnWindows 专门钉住 Windows 的隐性重定位：
// `\foo` 能通过 filepath.IsAbs，却按「当前盘符」解析。
func TestBrowseRejectsRootedButDriveLessOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅在 Windows 上有这些易被误判为绝对路径的形式")
	}
	for _, p := range []string{`\Windows`, `/Windows`, `\\`, `\\server`} {
		rec, _ := browseReq(t, browsePath(p))
		if rec.Code != 400 {
			t.Fatalf("%q 状态码 = %d，期望 400（不是完整限定路径）", p, rec.Code)
		}
	}
}

// TestBrowseRejectsFile 传文件必须报错，而不是返回空列表。
// 空列表会被前端读成「这个目录没有子目录」，掩盖用户选错对象的事实。
func TestBrowseRejectsFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, body := browseReq(t, browsePath(f))
	if rec.Code != 400 {
		t.Fatalf("传文件状态码 = %d，期望 400", rec.Code)
	}
	if msg, _ := body["error"].(string); !strings.Contains(msg, "不是目录") {
		t.Fatalf("error = %q，期望说明「不是目录」", msg)
	}
}

// TestBrowseMissingDirectory 目录不存在要给出可行动的提示。
func TestBrowseMissingDirectory(t *testing.T) {
	base := t.TempDir()
	rec, body := browseReq(t, browsePath(filepath.Join(base, "no-such")))
	if rec.Code != 400 {
		t.Fatalf("状态码 = %d，期望 400", rec.Code)
	}
	if msg, _ := body["error"].(string); !strings.Contains(msg, "不存在") {
		t.Fatalf("error = %q，期望包含「不存在」", msg)
	}
}

// TestBrowseEmptyDirectoryShape 空目录必须回 [] 而不是 null。
// null 会让前端在 .length 处炸掉，而这种 bug 只在「用户恰好选了个空目录」时出现。
func TestBrowseEmptyDirectoryShape(t *testing.T) {
	dir := t.TempDir()
	rec, body := browseReq(t, browsePath(dir))
	if rec.Code != 200 {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	if body["entries"] == nil {
		t.Fatal("空目录的 entries 是 null，期望 []")
	}
	if n := len(body["entries"].([]interface{})); n != 0 {
		t.Fatalf("空目录条目数 = %d，期望 0", n)
	}
	if body["truncated"] != false {
		t.Fatalf("truncated = %v，期望 false", body["truncated"])
	}
}

// TestBrowseTruncates 超过上限时截断并置位 truncated，
// 让界面能说出「还有更多未显示」，而不是让用户以为目录就这么点东西。
func TestBrowseTruncates(t *testing.T) {
	if testing.Short() {
		t.Skip("要建 1005 个目录，-short 下跳过")
	}
	dir := t.TempDir()
	for i := 0; i < maxBrowseEntries+5; i++ {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("d%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_, body := browseReq(t, browsePath(dir))
	if n := len(body["entries"].([]interface{})); n != maxBrowseEntries {
		t.Fatalf("条目数 = %d，期望 %d", n, maxBrowseEntries)
	}
	if body["truncated"] != true {
		t.Fatalf("truncated = %v，期望 true", body["truncated"])
	}
}

// TestFullyQualifiedWindowsForms 单测判定本身：这些形式在 Windows 上
// 必须区分开，因为「能通过 IsAbs」不等于「指向固定位置」。
func TestFullyQualifiedWindowsForms(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows 专有路径形式")
	}
	ok := []string{`C:\`, `C:\coding`, `D:/coding`, `\\server\share`, `\\server\share\dir`}
	for _, p := range ok {
		if !fullyQualified(p) {
			t.Fatalf("%q 应判定为完整限定路径", p)
		}
	}
	bad := []string{``, `coding`, `\coding`, `/coding`, `\\`, `\\server`}
	for _, p := range bad {
		if fullyQualified(p) {
			t.Fatalf("%q 不应判定为完整限定路径", p)
		}
	}
}