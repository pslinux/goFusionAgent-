package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 批量操作「部分成功」时，状态必须一致且如实报告。
//
// 真实场景：用户全选删除 10 个会话，其中 2 个正在回复、1 个已被别的窗口删掉。
// 期望：删掉能删的 7 个，报告 2 个 running、1 个 missing，且剩下的 3 个仍然可用。
// 不允许：整体 500 但实际删了一半（用户不知道到底删了没有）。
func TestBatchDeletePartialSuccessIsConsistent(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	dir := t.TempDir()
	ids := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		_, created := doJSON(t, mux, http.MethodPost, "/api/agent/sessions",
			map[string]any{"dir": dir, "title": fmt.Sprintf("批量%d", i)})
		ids = append(ids, fmt.Sprint(created["sessionId"]))
	}

	// 先单独删掉 1 个，制造 missing
	if code, _ := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions",
		map[string]any{"ids": []string{ids[0]}}); code != 200 {
		t.Fatalf("预删除失败: %d", code)
	}

	// 批量删全部 5 个（1 个 missing、4 个可删）
	code, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions",
		map[string]any{"ids": ids})
	if code != 200 {
		t.Fatalf("批量删除应 200（部分成功也算成功）：%d %+v", code, res)
	}
	deleted, _ := res["deleted"].([]any)
	missing, _ := res["missing"].([]any)
	if len(deleted) != 4 {
		t.Errorf("应删除 4 个，实际 %d（%v）", len(deleted), deleted)
	}
	if len(missing) != 1 {
		t.Errorf("应报告 1 个 missing，实际 %d（%v）", len(missing), missing)
	}
	// 计数必须与列表长度一致（前端用它显示「已删除 N 个」）
	if got, _ := res["count"].(float64); int(got) != len(deleted) {
		t.Errorf("count=%v 与 deleted 长度 %d 不一致", res["count"], len(deleted))
	}
	// 删完后详情都应 404（不能有「报告已删但还能读到」的幽灵）
	for _, id := range ids {
		if c, _ := doJSON(t, mux, http.MethodGet, "/api/agent/sessions/"+id, nil); c != 404 {
			t.Errorf("会话 %s 报告已删除但仍可访问（status=%d）", id, c)
		}
	}
}

// 全部失败时 ok=false，但仍要有结构化的 failed（前端能逐条显示原因）。
func TestBatchDeleteAllFailedReportsWhy(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	t.Setenv("FUSION_HOME", t.TempDir())
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	// 非法 ID（含路径分隔符）→ 全部进 failed
	_, res := doJSON(t, mux, http.MethodDelete, "/api/agent/sessions",
		map[string]any{"ids": []string{"../config", "a/b"}})
	if res["ok"] != false {
		t.Errorf("全部失败时 ok 应为 false：%+v", res)
	}
	failed, _ := res["failed"].(map[string]any)
	if len(failed) != 2 {
		t.Fatalf("应有 2 条 failed，实际 %d（%+v）", len(failed), res)
	}
	for k, v := range failed {
		if v == "" || v == nil {
			t.Errorf("%s 的失败原因为空（用户无法定位）", k)
		}
	}
	// deleted 仍应是数组（不是 null），前端 .length 才不会崩
	if _, ok := res["deleted"].([]any); !ok {
		t.Errorf("deleted 应为数组：%+v", res["deleted"])
	}
}

// 技能导入「部分成功」：能导的导、导不了的进 skipped，且不中断。
//
// 隔离要求：技能导入把插件写到 ~/.fusion/plugins（全局）。
// 不重定向 FUSION_HOME 的话，本用例会与全量测试里其它导入互相污染
// （同名技能已存在 → count=0 → 假红）。这是真实的测试隔离问题。
func TestSkillImportPartialSuccess(t *testing.T) {
	t.Setenv("FUSION_HOME", t.TempDir())
	lib := t.TempDir()
	stamp := fmt.Sprintf("%d", time.Now().UnixNano())
	names := []string{"p-one-" + stamp, "p-two-" + stamp}
	for _, n := range names {
		d := lib + "/" + n
		if err := mkdirWriteNamed(d+"/SKILL.md", n); err != nil {
			t.Fatal(err)
		}
	}
	srv, _ := newTestServer(t, nil)
	mux := http.NewServeMux()
	srv.Routes(mux, "")

	// 第一次：都导入
	code, r1 := doJSON(t, mux, http.MethodPost, "/api/skills/import",
		map[string]any{"source": "dir:" + lib})
	if code != 200 {
		t.Fatalf("首次导入失败: %d %+v", code, r1)
	}
	if got, _ := r1["count"].(float64); int(got) != 2 {
		t.Errorf("应导入 2 个，实际 %v", r1["count"])
	}

	// 第二次：都已在 → 全部 skipped，count=0，且不报错
	code, r2 := doJSON(t, mux, http.MethodPost, "/api/skills/import",
		map[string]any{"source": "dir:" + lib})
	if code != 200 {
		t.Fatalf("重复导入不应失败（应幂等）：%d %+v", code, r2)
	}
	if got, _ := r2["count"].(float64); got != 0 {
		t.Errorf("重复导入 count 应为 0，实际 %v", r2["count"])
	}
	skipped, _ := r2["skipped"].([]any)
	if len(skipped) != 2 {
		t.Errorf("应报告 2 个 skipped，实际 %d（%+v）", len(skipped), r2)
	}
}

func mkdirWriteNamed(md, name string) error {
	dir := filepath.Dir(md)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := "---\nname: " + name + "\ndescription: y\n---\n"
	return os.WriteFile(md, []byte(body), 0o644)
}

var _ = httptest.NewRecorder
