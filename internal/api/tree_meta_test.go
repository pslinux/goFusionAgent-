package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 目录也要带修改时间 / 创建时间：
// 文件管理器的「修改时间」列对目录同样适用，且用户按时间排序时
// 不展开子项也要有依据。目录**不该**带 size（递归统计会在深树上卡住接口）。
func TestHandleTreeDirTimeFields(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "subdir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// 把目录 mtime 设成确定的过去时间，避免与「刚刚」混淆
	old := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(sub, old, old); err != nil {
		t.Skipf("当前文件系统不支持改目录时间：%v", err)
	}

	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleTree(rec, httptest.NewRequest(http.MethodGet, "/api/tree?dir="+root, nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []DirItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var dir *DirItem
	for i := range body.Items {
		if body.Items[i].Name == "subdir" {
			dir = &body.Items[i]
		}
	}
	if dir == nil {
		t.Fatalf("subdir 不在树里：%+v", body.Items)
	}
	if !dir.IsDir {
		t.Fatal("subdir 应被标为目录")
	}
	if dir.DirMTime == "" {
		t.Error("目录缺 dirMtime：按修改时间排序时目录会全部落到末尾")
	}
	if dir.DirMTime != "" {
		got, err := time.Parse(time.RFC3339, dir.DirMTime)
		if err != nil {
			t.Errorf("dirMtime 不是 RFC3339：%q", dir.DirMTime)
		} else if d := got.Sub(old); d > 2*time.Second || d < -2*time.Second {
			t.Errorf("dirMtime = %v，期望约 %v（差 %v）", got, old, d)
		}
	}
	if dir.Size != 0 {
		t.Errorf("目录不该带 size（递归统计会卡住接口），实际 %d", dir.Size)
	}
	if dir.Ext != "" {
		t.Errorf("目录不该带 ext，实际 %q", dir.Ext)
	}
}

// 文件要同时给 mtime 与 ctime。
// 某些平台 ctime 退回 mtime（见 ctime_unix.go），所以只断言「非空且可解析」，
// 不断言两者必须不同——那会在 Linux CI 上假失败。
func TestHandleTreeFileCtime(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "note.md")
	if err := os.WriteFile(p, []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleTree(rec, httptest.NewRequest(http.MethodGet, "/api/tree?dir="+root, nil))

	var body struct {
		Items []DirItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var f *DirItem
	for i := range body.Items {
		if body.Items[i].Name == "note.md" {
			f = &body.Items[i]
		}
	}
	if f == nil {
		t.Fatalf("note.md 不在树里")
	}
	if f.CTime == "" {
		t.Fatal("文件缺 ctime：前端「创建时间」列会永远是空")
	}
	if _, err := time.Parse(time.RFC3339, f.CTime); err != nil {
		t.Errorf("ctime 不是 RFC3339：%q", f.CTime)
	}
}

// createdTime 必须永不 panic、永不返回零值。
// 零值在界面上会渲染成 1970-01-01，看起来像数据损坏。
func TestCreatedTimeNeverZero(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	got := createdTime(fi)
	if got.IsZero() {
		t.Fatal("createdTime 返回零值：界面上会显示 1970-01-01")
	}
	// 只要落在「文件系统可信范围」内即可（不要早于 2000 年，也不要晚于现在+1天）
	if got.Year() < 2000 {
		t.Errorf("createdTime = %v，早于 2000 年，明显不可信", got)
	}
	if got.After(time.Now().Add(24 * time.Hour)) {
		t.Errorf("createdTime = %v，晚于现在一天，明显不可信（时区/纪元换算错了？）", got)
	}
}