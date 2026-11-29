package agentcore

import (
	"os"
	"path/filepath"
	"testing"
)

// 各来源的目录结构差异是本功能的主要风险，逐个用临时目录模拟并断言。
func TestScanSkillDirsFlatLayout(t *testing.T) {
	root := t.TempDir()
	mkSkill(t, filepath.Join(root, "bailian-cli"), "bailian-cli", "阿里云百炼 CLI")
	mkSkill(t, filepath.Join(root, "pdf"), "pdf", "PDF 处理")

	hits := scanSkillDirs(root)
	if len(hits) != 2 {
		t.Fatalf("应扫到 2 个技能，实际 %d: %+v", len(hits), hits)
	}
	names := map[string]bool{}
	for _, h := range hits {
		names[h.Name] = true
	}
	if !names["bailian-cli"] || !names["pdf"] {
		t.Fatalf("技能名不对: %+v", names)
	}
}

// VS Code 同步插件是多层目录：.../agent-plugins/<host>/<id>/.plugin/plugin.json
// 技能目录层级不固定，必须递归。
func TestScanSkillDirsNestedVSCodePlugin(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "vscode-synced-customization-agent-host-copilotcli-2089993617", "829298207", "skills", "review")
	mkSkill(t, deep, "code-review", "代码审查流程")

	hits := scanSkillDirs(root)
	if len(hits) != 1 || hits[0].Name != "code-review" {
		t.Fatalf("递归扫描失败: %+v", hits)
	}
}

// CodeBuddy 插件在 cache/<marketplace>/<plugin>/<version>/，版本目录名可能是 unknown。
// 我们的做法是读 installed_plugins.json 的 installPath，而不是猜目录。
func TestCodeBuddyPluginDirsFromManifest(t *testing.T) {
	home := t.TempDir()
	installA := filepath.Join(home, ".codebuddy", "plugins", "cache", "official", "pptx", "unknown")
	installB := filepath.Join(home, ".codebuddy", "plugins", "cache", "official", "pdf", "1.0.0")
	mkSkill(t, installA, "pptx", "生成 PPT")
	mkSkill(t, installB, "pdf", "处理 PDF")

	manifest := filepath.Join(home, ".codebuddy", "plugins", "installed_plugins.json")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	// 故意带 BOM：真实文件常见（Windows 工具写出）
	payload := "\ufeff" + `{"version":2,"plugins":{
		"pptx@official":[{"scope":"user","installPath":"` + jsonPath(installA) + `","version":"unknown"}],
		"pdf@official":[{"scope":"user","installPath":"` + jsonPath(installB) + `","version":"1.0.0"}],
		"gone@official":[{"scope":"user","installPath":"` + jsonPath(filepath.Join(home, "nope")) + `"}]
	}}`
	if err := os.WriteFile(manifest, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	dirs := codeBuddyPluginDirs(home)
	if len(dirs) != 2 {
		t.Fatalf("应解析出 2 个存在的 installPath，实际 %d: %v", len(dirs), dirs)
	}
	total := 0
	for _, d := range dirs {
		total += len(scanSkillDirs(d))
	}
	if total != 2 {
		t.Fatalf("应扫到 2 个技能，实际 %d", total)
	}
}

// 不存在的来源不应报错，只是扫描不到（面板要显示「未检测到」）。
func TestScanSkillDirsMissingRoot(t *testing.T) {
	if got := scanSkillDirs(filepath.Join(t.TempDir(), "nope")); len(got) != 0 {
		t.Fatalf("不存在的目录应返回空: %+v", got)
	}
}

// 深目录里的 node_modules 不应被当成技能来源（否则会扫爆且误导入）。
func TestScanSkillDirsSkipsNodeModules(t *testing.T) {
	root := t.TempDir()
	mkSkill(t, filepath.Join(root, "node_modules", "jest", "skills", "x"), "jest-x", "不该被导入")
	mkSkill(t, filepath.Join(root, "real"), "real-skill", "真正的技能")

	hits := scanSkillDirs(root)
	if len(hits) != 1 || hits[0].Name != "real-skill" {
		t.Fatalf("应跳过 node_modules，实际: %+v", hits)
	}
}

// 名称优先取 front matter；没有则用目录名（否则导入后名字变了，用户找不到）。
func TestScanSkillDirsNamePrecedence(t *testing.T) {
	root := t.TempDir()
	// 有 front matter 的 name
	withFM := filepath.Join(root, "dir-a")
	if err := os.MkdirAll(withFM, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withFM, "SKILL.md"),
		[]byte("---\nname: 真实名字\ndescription: d\n---\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 没有 front matter：用目录名
	mkSkillBare(t, filepath.Join(root, "dir-b"))

	hits := scanSkillDirs(root)
	if len(hits) != 2 {
		t.Fatalf("应扫到 2 个: %+v", hits)
	}
	names := map[string]bool{}
	for _, h := range hits {
		names[h.Name] = true
	}
	if !names["真实名字"] {
		t.Errorf("应优先使用 front matter 的 name: %+v", names)
	}
	if !names["dir-b"] {
		t.Errorf("没有 front matter 时应用目录名: %+v", names)
	}
}

// 来源列表必须如实反映「本机有没有」（面板据此禁用复选框）。
func TestSkillImportSourcesShape(t *testing.T) {
	srcs := SkillImportSources()
	if len(srcs) == 0 {
		t.Fatal("应返回至少一个来源")
	}
	want := map[string]bool{"claude": true, "gemini": true, "codex": true,
		"copilot": true, "vscode": true, "codebuddy": true}
	for _, s := range srcs {
		if !want[s.ID] {
			t.Errorf("意外的来源 ID: %s", s.ID)
		}
		if s.Name == "" {
			t.Errorf("来源 %s 缺少显示名", s.ID)
		}
		if s.Exists && s.SkillNum < 0 {
			t.Errorf("来源 %s 技能数不应为负", s.ID)
		}
	}
}

// dir:<路径> 允许导入任意目录（用户自己的技能库）。
func TestSkillImportRootsCustomDir(t *testing.T) {
	dir := t.TempDir()
	roots, err := skillImportRoots("dir:" + dir)
	if err != nil {
		t.Fatalf("自定义目录应被接受: %v", err)
	}
	// Windows 上 t.TempDir() 返回短名（如 RUNNER~1），与传入的长名不同，
	// 因此按「同一路径」而非「逐字节相同」比较。
	if len(roots) != 1 || !samePathForTest(roots[0], dir) {
		t.Fatalf("解析结果不对: %v", roots)
	}
	// 空路径应明确报错
	if _, err := skillImportRoots("dir:"); err == nil {
		t.Fatal("dir: 空路径应报错")
	}
	// 未知来源应报错并列出可选值
	if _, err := skillImportRoots("photoshop"); err == nil {
		t.Fatal("未知来源应报错")
	}
}

// ---------- 测试辅助 ----------

func mkSkill(t *testing.T, dir, name, desc string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkSkillBare(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# 没有 front matter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// jsonPath 把 Windows 路径转成 JSON 字符串内容（反斜杠要转义）。
func jsonPath(p string) string {
	out := ""
	for _, r := range p {
		if r == '\\' {
			out += `\\`
			continue
		}
		out += string(r)
	}
	return out
}

// samePathForTest 比较两个路径是否指向同一位置（容忍 Windows 8.3 短名）。
func samePathForTest(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	if ca == cb {
		return true
	}
	// 同一目标经 EvalSymlinks/短名展开后应一致；失败就退回忽略大小写比较
	ra, e1 := filepath.EvalSymlinks(ca)
	rb, e2 := filepath.EvalSymlinks(cb)
	if e1 == nil && e2 == nil && ra == rb {
		return true
	}
	return false
}
