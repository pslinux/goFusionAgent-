package agentcore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// ArtifactPaths 是「Agent 生成的文件」清单的唯一来源。
//
// 它必须和工具的真实行为一致：工具写哪里，清单就记哪里；
// 工具没写（路径越界/参数错/目标不存在）就不记。断言围绕这一点。

func artifactRT(t *testing.T) (*Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	rt := NewRuntime(DefaultSettings(), dir, AutoApprover{AllowAll: true})
	return rt, dir
}

func argsOf(t *testing.T, m map[string]any) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestArtifactPathsWriteFile(t *testing.T) {
	rt, dir := artifactRT(t)
	p := filepath.Join(dir, "out.md")
	if err := os.WriteFile(p, []byte("# x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := rt.ArtifactPaths(ToolCall{Name: "write_file", Args: argsOf(t, map[string]any{"path": "out.md"})})
	if len(got) != 1 || filepath.Base(got[0]) != "out.md" {
		t.Fatalf("相对路径应解析为工作目录下的绝对路径，实际 %v", got)
	}
}

// 读工具不产生文件：把它们记进清单会让「生成了什么」失去意义。
func TestArtifactPathsIgnoresReadTools(t *testing.T) {
	rt, _ := artifactRT(t)
	for _, name := range []string{"read_file", "list_dir", "grep", "glob", "run_command"} {
		if got := rt.ArtifactPaths(ToolCall{Name: name, Args: argsOf(t, map[string]any{"path": "."})}); len(got) != 0 {
			t.Errorf("%s 不应产生产物，实际 %v", name, got)
		}
	}
}

// 目标文件不存在（工具其实失败了）时不该入清单。
func TestArtifactPathsRequiresExistingFile(t *testing.T) {
	rt, _ := artifactRT(t)
	if got := rt.ArtifactPaths(ToolCall{Name: "edit_file", Args: argsOf(t, map[string]any{"path": "ghost.txt"})}); len(got) != 0 {
		t.Fatalf("不存在的文件不应入清单：%v", got)
	}
}

// 路径越界（工作目录之外）同样不该入清单：那是被拒绝的写操作。
func TestArtifactPathsRejectsOutsideWorkspace(t *testing.T) {
	rt, _ := artifactRT(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := rt.ArtifactPaths(ToolCall{Name: "write_file", Args: argsOf(t, map[string]any{"path": outside})}); len(got) != 0 {
		t.Fatalf("越界路径不应入清单：%v", got)
	}
}

// apply_patch 可能一次改多个文件；只取 +++ 侧（写入后的真实路径）。
func TestArtifactPathsApplyPatch(t *testing.T) {
	rt, dir := artifactRT(t)
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	patch := "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n" +
		"--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+new\n"
	got := rt.ArtifactPaths(ToolCall{Name: "apply_patch", Args: argsOf(t, map[string]any{"patch": patch})})
	if len(got) != 2 {
		t.Fatalf("应识别出 2 个目标文件，实际 %d：%v", len(got), got)
	}
	for _, p := range got {
		if filepath.Dir(p) != filepath.Clean(dir) {
			t.Errorf("路径应在工作目录内：%s", p)
		}
	}
}

// 新建文件的 diff 里 --- 是 /dev/null，仍有 +++；
// 删除文件只有 +++ /dev/null，不能当成产物。
func TestArtifactPathsApplyPatchSkipsDeleted(t *testing.T) {
	rt, dir := artifactRT(t)
	if err := os.WriteFile(filepath.Join(dir, "gone.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	patch := "--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n"
	if got := rt.ArtifactPaths(ToolCall{Name: "apply_patch", Args: argsOf(t, map[string]any{"patch": patch})}); len(got) != 0 {
		t.Fatalf("删除目标不应入清单：%v", got)
	}
}
