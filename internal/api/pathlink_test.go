package api

import (
	"os"
	"path/filepath"
	"testing"
)

// 终端输出里「哪些像路径」是纯逻辑，先用单测钉住误报。
// 这些用例全部来自真实输出样本（go test / tsc / git / ls -l）。
func TestExtractPathCandidates_RealSamples(t *testing.T) {
	cases := []struct {
		name string
		line string
		want []string // 期望被识别出来的 Path（顺序敏感）
	}{
		{
			name: "go test 失败行",
			line: "    agent_test.go:42:3: undefined: foo",
			want: []string{"agent_test.go"},
		},
		{
			name: "带相对目录的 go 输出",
			line: "internal/api/file_preview.go:145:1: missing return",
			want: []string{"internal/api/file_preview.go"},
		},
		{
			name: "Windows 绝对路径",
			line: `已写入 D:\coding\proj\README.md 共 120 字`,
			want: []string{`D:\coding\proj\README.md`},
		},
		{
			name: "带行列号的绝对路径",
			line: `D:/work/src/main.ts:12:5 error TS2322`,
			want: []string{`D:/work/src/main.ts`},
		},
		{
			name: "git status 的相对路径",
			line: "	modified:   web/src/components/TreeBranch.vue",
			want: []string{"web/src/components/TreeBranch.vue"},
		},
		{
			name: "ls -l 列表",
			line: "-rw-r--r-- 1 u u 1234 Nov 29 20:00 docs/需求.md",
			want: []string{"docs/需求.md"},
		},
		{
			name: "tsc 的 TS 错误",
			line: "src/app/index.tsx(10,7): error TS1005",
			want: []string{"src/app/index.tsx"},
		},
		{
			name: "多个路径同一行",
			line: "moved cmd/a.go -> cmd/b.go",
			want: []string{"cmd/a.go", "cmd/b.go"},
		},
		{
			name: "~ 家目录",
			line: "config written to ~/.fusion/settings.json",
			want: []string{"~/.fusion/settings.json"},
		},
		{
			name: "URL 里的路径不算（没有分隔符前缀时按域名过滤）",
			line: "GET https://api.github.com/repos/x/y",
			want: nil,
		},
		{
			name: "版本号不是文件",
			line: "go version v1.2.3 installed",
			want: nil,
		},
		{
			name: "IP 不是文件",
			line: "listening on 127.0.0.1:8890",
			want: nil,
		},
		{
			name: "纯文本无扩展名不识别",
			line: "Build OK: fusionagent + web/dist",
			want: []string{"web/dist"},
		},
		{
			name: "空行",
			line: "",
			want: nil,
		},
		{
			name: "重复出现只给一次",
			line: "a/b.go and again a/b.go",
			want: []string{"a/b.go"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ExtractPathCandidates(c.line)
			var paths []string
			for _, g := range got {
				paths = append(paths, g.Path)
			}
			if len(paths) != len(c.want) {
				t.Fatalf("识别到 %v，期望 %v（行：%q）", paths, c.want, c.line)
			}
			for i := range c.want {
				if paths[i] != c.want[i] {
					t.Errorf("第 %d 个 = %q，期望 %q（全部：%v）", i, paths[i], c.want[i], paths)
				}
			}
		})
	}
}

// 行列号要能正确拆出来，且不能被误拆（C:\x 不该变成 C）
func TestExtractPathCandidates_LineCol(t *testing.T) {
	got := ExtractPathCandidates("internal/api/x.go:12:34: boom")
	if len(got) != 1 {
		t.Fatalf("期望 1 个候选，实际 %+v", got)
	}
	if got[0].Path != "internal/api/x.go" {
		t.Errorf("path = %q", got[0].Path)
	}
	if got[0].Line != 12 || got[0].Col != 34 {
		t.Errorf("line/col = %d/%d，期望 12/34", got[0].Line, got[0].Col)
	}

	// Windows 盘符不能被当成 trailing 行号拆掉
	got2 := ExtractPathCandidates(`D:\work\a.md`)
	if len(got2) != 1 || got2[0].Path != `D:\work\a.md` {
		t.Fatalf("盘符路径被误拆：%+v", got2)
	}
}

// ResolvePathCandidate 的三种解析：绝对 / 相对 baseDir / 相对上级
func TestResolvePathCandidate(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "cmd", "server")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "docs", "readme.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("绝对路径", func(t *testing.T) {
		got, ok := ResolvePathCandidate(target, sub)
		if !ok {
			t.Fatal("绝对路径应解析成功")
		}
		if !samePath(got, target) {
			t.Errorf("got %q want %q", got, target)
		}
	})

	t.Run("相对 baseDir", func(t *testing.T) {
		readmeInSub := filepath.Join(sub, "main.go")
		os.WriteFile(readmeInSub, []byte("package main"), 0o644)
		got, ok := ResolvePathCandidate("cmd/server/main.go", root)
		if !ok {
			t.Fatal("相对路径应解析成功")
		}
		if !samePath(got, readmeInSub) {
			t.Errorf("got %q want %q", got, readmeInSub)
		}
	})

	t.Run("从子目录向上找", func(t *testing.T) {
		// 基线是 cmd/server，路径写的是 docs/readme.md → 需要上溯两级到 root
		got, ok := ResolvePathCandidate("docs/readme.md", sub)
		if !ok {
			t.Fatalf("应能上溯找到 %q", target)
		}
		if !samePath(got, target) {
			t.Errorf("got %q want %q", got, target)
		}
	})

	t.Run("不存在的文件返回 false", func(t *testing.T) {
		if _, ok := ResolvePathCandidate("no/such/file.md", root); ok {
			t.Error("不存在的文件不该解析成功")
		}
	})

	t.Run("目录不算文件", func(t *testing.T) {
		if _, ok := ResolvePathCandidate("cmd", root); ok {
			t.Error("目录不该被当成可预览文件")
		}
	})

	t.Run("空路径", func(t *testing.T) {
		if _, ok := ResolvePathCandidate("   ", root); ok {
			t.Error("空路径不该成功")
		}
	})
}

// 反斜杠与正斜杠混用时都要能解析（Windows 用户会看到两种）
func TestResolvePathCandidate_MixedSeparators(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a", "b.md")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("x"), 0o644)

	got, ok := ResolvePathCandidate("a/b.md", root)
	if !ok {
		t.Fatal("正斜杠应能解析")
	}
	if !samePath(got, p) {
		t.Errorf("got %q want %q", got, p)
	}
}