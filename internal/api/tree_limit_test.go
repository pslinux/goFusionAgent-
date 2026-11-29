package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 大目录必须被截断，且如实告知真实条数。
//
// 实测依据：一个含 10516 项的目录（%TEMP%）返回 2.4MB JSON，
// 后端 53ms 就吐完了，但浏览器解析 + 渲染 1 万行 DOM 会卡死数秒，
// 用户看到的是「面板挂了」。截断 + 明确提示是唯一可行的做法。
func TestTreeTruncatesHugeDir(t *testing.T) {
	root := t.TempDir()
	// 造 1500 个文件（超过 maxTreeItems=1200）
	for i := 0; i < 1500; i++ {
		name := filepath.Join(root, "f"+strings.Repeat("0", 4)+testItoa(i)+".txt")
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	rec := doReq(mux, http.MethodGet, "/api/tree?dir="+urlQueryEscape(root), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) > maxTreeItems {
		t.Fatalf("返回 %d 项，超过上限 %d（前端会卡死）", len(items), maxTreeItems)
	}
	if len(items) != maxTreeItems {
		t.Errorf("应恰好返回上限 %d 项，实际 %d", maxTreeItems, len(items))
	}
	if body["truncated"] != true {
		t.Error("truncated 应为 true（前端要提示用户）")
	}
	if got, _ := body["total"].(float64); int(got) != 1500 {
		t.Errorf("total 应为真实条数 1500，实际 %v", body["total"])
	}
	if body["limit"] == nil {
		t.Error("应返回 limit（便于前端显示具体数字）")
	}
}

// 小目录不截断，且 truncated=false（避免前端误报）。
func TestTreeSmallDirNotTruncated(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(filepath.Join(root, "a"+testItoa(i)+".txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	body := decodeMap(doReq(mux, http.MethodGet, "/api/tree?dir="+urlQueryEscape(root), nil).Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) != 5 {
		t.Fatalf("应有 5 项，实际 %d", len(items))
	}
	if body["truncated"] == true {
		t.Error("小目录不应标记 truncated")
	}
	if got, _ := body["total"].(float64); int(got) != 5 {
		t.Errorf("total 应为 5，实际 %v", body["total"])
	}
}

// 搜索过滤：在超大目录里用 q 缩小范围，不应被上限影响。
func TestTreeFilterBeatsLimit(t *testing.T) {
	root := t.TempDir()
	// 1500 个无关文件 + 3 个目标文件
	for i := 0; i < 1500; i++ {
		_ = os.WriteFile(filepath.Join(root, "noise"+testItoa(i)+".txt"), []byte("x"), 0o644)
	}
	for i := 0; i < 3; i++ {
		_ = os.WriteFile(filepath.Join(root, "needle"+testItoa(i)+".md"), []byte("x"), 0o644)
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	body := decodeMap(doReq(mux, http.MethodGet,
		"/api/tree?dir="+urlQueryEscape(root)+"&q=needle", nil).Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("过滤后应只有 3 项，实际 %d（total=%v truncated=%v）",
			len(items), body["total"], body["truncated"])
	}
	if body["truncated"] == true {
		t.Error("过滤后未超上限，不应标记 truncated")
	}
}

// 目录不许缩写：子目录必须优先出现（截断时也不该全被文件名挤掉）。
func TestTreeDirsFirstEvenWhenTruncated(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 1300; i++ {
		_ = os.WriteFile(filepath.Join(root, "file"+testItoa(i)+".txt"), []byte("x"), 0o644)
	}
	if err := os.MkdirAll(filepath.Join(root, "zzz-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	body := decodeMap(doReq(mux, http.MethodGet, "/api/tree?dir="+urlQueryEscape(root), nil).Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) == 0 {
		t.Fatal("返回为空")
	}
	first, _ := items[0].(map[string]any)
	if first["name"] != "zzz-dir" {
		t.Errorf("目录应排在第一位，实际首位是 %v", first["name"])
	}
	if first["isDir"] != true {
		t.Error("首位应为目录")
	}
}

func testItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// 编译期确认 httptest 使用（doReq 在别的测试文件里）
var _ = httptest.NewRecorder
