package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"fusionagent/internal/config"
)

// 「Agent 生成的文件」台账的契约测试。
//
// 这一层最容易被误解成「再加一个文件列表」，所以断言必须咬住三件事：
//  1. 只记真被写过的文件（同一个路径只保留一行）；
//  2. 按目录过滤（别的项目的产物不该出现在当前工作区）；
//  3. 「清空列表」不能删磁盘文件。

func artifactTestServer(t *testing.T) (string, *Server) {
	t.Helper()
	dir := t.TempDir()
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Tree = append(c.Tree, config.TreeNode{Path: dir, AgentID: "__shell__", Agent: "Shell"})
	})
	// 台账落到临时目录：否则测试会污染真实用户目录里的 artifacts.json
	srv.artifacts = &artifactLedger{path: filepath.Join(t.TempDir(), "artifacts.json")}
	return dir, srv
}

func TestArtifactLedgerRecordDedupes(t *testing.T) {
	dir, srv := artifactTestServer(t)
	p := filepath.Join(dir, "out.md")
	if err := os.WriteFile(p, []byte("# hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.artifacts.record([]string{p}, "write_file", "fusion", "s-1")
	srv.artifacts.record([]string{p}, "edit_file", "fusion", "s-1")

	items := srv.artifacts.list(dir, 0)
	if len(items) != 1 {
		t.Fatalf("同一路径应只保留一行，实际 %d 行：%+v", len(items), items)
	}
	if items[0].Tool != "edit_file" {
		t.Errorf("应更新为最近一次工具，实际 %q", items[0].Tool)
	}
	if items[0].Kind != "markdown" {
		t.Errorf("kind 应由扩展名推导为 markdown，实际 %q", items[0].Kind)
	}
	if items[0].Session != "s-1" {
		t.Errorf("会话应可追溯，实际 %q", items[0].Session)
	}
}

// 记录一个不存在的文件必须被跳过：否则用户点开看到「文件不存在」，
// 会以为是产物丢失，而实际是工具写失败。
func TestArtifactLedgerSkipsMissing(t *testing.T) {
	dir, srv := artifactTestServer(t)
	srv.artifacts.record([]string{filepath.Join(dir, "nope.md")}, "write_file", "fusion", "s-1")
	if items := srv.artifacts.list("", 0); len(items) != 0 {
		t.Fatalf("不存在的文件不应入账：%+v", items)
	}
}

func TestArtifactLedgerFiltersByDir(t *testing.T) {
	root, srv := artifactTestServer(t)
	other := t.TempDir()
	a := filepath.Join(root, "a.txt")
	b := filepath.Join(root, "sub", "b.txt")
	c := filepath.Join(other, "c.txt")
	for _, p := range []string{a, b, c} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv.artifacts.record([]string{a, b, c}, "write_file", "fusion", "s-1")

	inRoot := srv.artifacts.list(root, 0)
	if len(inRoot) != 2 {
		t.Fatalf("应只返回 root 及其子目录下的 2 个文件，实际 %d：%+v", len(inRoot), inRoot)
	}
	if all := srv.artifacts.list("", 0); len(all) != 3 {
		t.Fatalf("dir 为空表示全部，应为 3，实际 %d", len(all))
	}
	// 空 dir 不能退化成「当前工作目录」：那是最容易写错的一处
	if n := srv.artifacts.clear(""); n != 3 {
		t.Fatalf("清空全部应删 3 条，实际 %d", n)
	}
}

// 「清空」只清索引，不删文件——这是用户对「清空列表」的默认预期。
func TestArtifactClearKeepsFilesOnDisk(t *testing.T) {
	dir, srv := artifactTestServer(t)
	p := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.artifacts.record([]string{p}, "write_file", "fusion", "s-1")
	if n := srv.artifacts.clear(dir); n != 1 {
		t.Fatalf("应清掉 1 条，实际 %d", n)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("清空台账不得删除磁盘文件：%v", err)
	}
	if items := srv.artifacts.list("", 0); len(items) != 0 {
		t.Fatalf("清空后应为空：%+v", items)
	}
}

// 台账要能落盘并重新读回（服务重启后左侧列表不该清空）。
func TestArtifactLedgerPersists(t *testing.T) {
	dir, srv := artifactTestServer(t)
	p := filepath.Join(dir, "persist.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.artifacts.record([]string{p}, "write_file", "fusion", "s-1")

	reloaded := &artifactLedger{path: srv.artifacts.path}
	reloaded.load()
	if items := reloaded.list("", 0); len(items) != 1 {
		t.Fatalf("重启后应读回 1 条，实际 %d", len(items))
	}
}

func TestScanArtifactsSkipsNoiseDirs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node_modules", "x", "a.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := scanArtifacts(dir, 60)
	if len(got) != 1 || got[0].Name != "new.md" {
		t.Fatalf("应只扫到 new.md（跳过 node_modules），实际 %+v", got)
	}
	if got[0].Source != "scan" {
		t.Errorf("扫描结果的来源应为 scan，实际 %q", got[0].Source)
	}
}

// 扫描结果并入台账时，内置 Agent 记过的条目优先（它有更准的工具/会话）。
func TestMergeScanKeepsBuiltinTool(t *testing.T) {
	dir, srv := artifactTestServer(t)
	p := filepath.Join(dir, "mixed.md")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.artifacts.record([]string{p}, "write_file", "fusion", "s-1")
	srv.artifacts.mergeScan(scanArtifacts(dir, 60))

	items := srv.artifacts.list("", 0)
	if len(items) != 1 {
		t.Fatalf("合并后仍应只有 1 条，实际 %d", len(items))
	}
	if items[0].Source != "builtin" || items[0].Tool != "write_file" {
		t.Fatalf("内置来源不应被扫描结果覆盖：%+v", items[0])
	}
}

// ---- HTTP 契约 ----

func TestArtifactsAPIListAndClear(t *testing.T) {
	dir, srv := artifactTestServer(t)
	p := filepath.Join(dir, "api.md")
	if err := os.WriteFile(p, []byte("# api"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.artifacts.record([]string{p}, "write_file", "fusion", "s-1")
	mux := newMux(srv)

	rec := doReq(mux, "GET", "/api/artifacts?dir="+urlQueryEscape(dir), nil)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(rec.Body.Bytes())
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("应返回 1 条，实际 %v", body["items"])
	}
	first, _ := items[0].(map[string]any)
	if first["name"] != "api.md" {
		t.Errorf("name=%v", first["name"])
	}

	rec = doReq(mux, "POST", "/api/artifacts/clear", map[string]any{"dir": dir})
	if rec.Code != 200 {
		t.Fatalf("clear status=%d body=%s", rec.Code, rec.Body.String())
	}
	if n, _ := decodeMap(rec.Body.Bytes())["removed"].(float64); int(n) != 1 {
		t.Errorf("removed=%v，期望 1", n)
	}
	// 空集合必须是 []（前端 .length 直接可用），不能是 null
	rec = doReq(mux, "GET", "/api/artifacts?dir="+urlQueryEscape(dir), nil)
	if items, _ := decodeMap(rec.Body.Bytes())["items"].([]any); items == nil || len(items) != 0 {
		t.Fatalf("清空后 items 应为 []，实际 %v", decodeMap(rec.Body.Bytes())["items"])
	}
}

func TestArtifactsAPIScanNeedsDir(t *testing.T) {
	_, srv := artifactTestServer(t)
	mux := newMux(srv)
	rec := doReq(mux, "GET", "/api/artifacts/scan", nil)
	if rec.Code != 400 {
		t.Fatalf("缺少 dir 应 400，实际 %d（%s）", rec.Code, rec.Body.String())
	}
}

func TestArtifactsAPIUnknownAction(t *testing.T) {
	_, srv := artifactTestServer(t)
	mux := newMux(srv)
	rec := doReq(mux, "GET", "/api/artifacts/nope", nil)
	if rec.Code != 404 {
		t.Fatalf("未知子路径应 404，实际 %d", rec.Code)
	}
}

// newMux 用真实路由表建 mux（不启动 HTTP 服务）。
func newMux(srv *Server) *http.ServeMux {
	mux := http.NewServeMux()
	srv.Routes(mux, "")
	return mux
}
