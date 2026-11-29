package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fusionagent/internal/db"
)

// 用户需求：会话历史记录；问题 + 反馈结果；掉线可续接。
// 这里锁定「轮次采集」的核心行为——它是整套功能的数据来源，
// 采集错了，历史与续接都会是空的或错配的。

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"\x1b[31m红色\x1b[0m":       "红色",
		"\x1b[1;32mOK\x1b[0m\r\n": "OK\n",
		"plain":                   "plain",
		"a\x1b[2Kb":               "ab", // 清行序列
	}
	for in, want := range cases {
		if got := stripANSI(in); got != want {
			t.Errorf("stripANSI(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// 采集：输入一行 + 回车 → 开始一轮；输出 → 累积；收尾后落库。
func TestTurnRecorderCapturesQuestionAndAnswer(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-1.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-1"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion", Dir: "D:\\x"})

	r := newTurnRecorder(s, sid)
	r.OnInput("你好，介绍一下自己\r")
	r.OnOutput("\x1b[32m我是 Fusion Agent\x1b[0m，可以帮你修别的 Agent。\r\n")
	// 手动收尾（避免等 2.5s 静默计时）
	r.mu.Lock()
	r.finishLocked("done")
	r.mu.Unlock()

	turns, total, err := s.db.ListTurns(sid, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("应有 1 轮，实际 %d", total)
	}
	got := turns[0]
	if got.Question != "你好，介绍一下自己" {
		t.Fatalf("question 不对：%q", got.Question)
	}
	if !contains(got.Answer, "我是 Fusion Agent") {
		t.Fatalf("answer 应包含反馈内容，实际 %q", got.Answer)
	}
	// ANSI 必须被清理，否则前端显示会乱
	if contains(got.Answer, "\x1b") {
		t.Fatalf("answer 仍含 ANSI：%q", got.Answer)
	}
}

// 回车提交空行不应产生轮次（避免误记）。
func TestTurnRecorderIgnoresEmptySubmit(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-2.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-2"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion"})

	r := newTurnRecorder(s, sid)
	r.OnInput("\r")
	r.OnInput("   \r")
	r.OnOutput("some output")
	r.mu.Lock()
	r.finishLocked("done")
	r.mu.Unlock()

	_, total, _ := s.db.ListTurns(sid, 10, 0)
	if total != 0 {
		t.Fatalf("空提交不应产生轮次，实际 %d", total)
	}
}

// 连续两轮：seq 递增，顺序正确。
func TestTurnRecorderSequentialTurns(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-3.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-3"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion"})

	r := newTurnRecorder(s, sid)
	for i, q := range []string{"第一问", "第二问"} {
		r.OnInput(q + "\r")
		r.OnOutput("答" + q)
		r.mu.Lock()
		r.finishLocked("done")
		r.mu.Unlock()
		_ = i
	}

	turns, total, _ := s.db.ListTurns(sid, 10, 0)
	if total != 2 {
		t.Fatalf("应有 2 轮，实际 %d", total)
	}
	if turns[0].Question != "第一问" || turns[1].Question != "第二问" {
		t.Fatalf("轮次顺序不对：%+v", turns)
	}
	if turns[0].Seq >= turns[1].Seq {
		t.Fatalf("seq 应递增：%d, %d", turns[0].Seq, turns[1].Seq)
	}
}

// 客户端掉线时，进行中的轮次要标记 detached，便于界面区分。
func TestTurnRecorderMarksDetached(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-4.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-4"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion"})

	r := newTurnRecorder(s, sid)
	r.OnInput("掉线期间的问题\r")
	r.OnOutput("仍在服务端跑完的回答")
	r.MarkDetached() // 模拟 ws 断开
	r.mu.Lock()
	r.finishLocked("done")
	r.mu.Unlock()

	turns, _, _ := s.db.ListTurns(sid, 10, 0)
	if len(turns) != 1 {
		t.Fatalf("应有 1 轮")
	}
	if !turns[0].Detached {
		t.Fatal("掉线期间完成的轮次应标记 detached")
	}
}

// 搜索：按关键词命中问题或回答。
func TestSearchTurns(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-5.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-5"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion"})

	r := newTurnRecorder(s, sid)
	r.OnInput("如何修复 minimax\r")
	r.OnOutput("安装 minimax-cli 即可")
	r.mu.Lock()
	r.finishLocked("done")
	r.mu.Unlock()

	hits, err := s.db.SearchTurns(sid, "minimax", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("应命中 1 条，实际 %d", len(hits))
	}
}

// 服务重启后，遗留的 running 轮次必须被标为 interrupted。
func TestMarkRunningTurnsInterrupted(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	isoDB, _ := db.Open(filepath.Join(t.TempDir(), "sess-test-6.db"))
	defer isoDB.Close()
	s.db = isoDB
	sid := "sess-test-6"
	_ = s.db.UpsertSessionStart(db.TerminalSession{ID: sid, AgentID: "fusion"})
	id, _ := s.db.StartTurn(sid, 1, "未完成的问")

	n, err := s.db.MarkSessionTurnsInterrupted()
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("应至少有 1 条被标记，实际 %d", n)
	}
	turns, _, _ := s.db.ListTurns(sid, 10, 0)
	if len(turns) == 0 || turns[0].Status != "interrupted" {
		t.Fatalf("状态应变为 interrupted，实际 %q", turns[0].Status)
	}
	_ = id
}

// 归档：跨日记录搬进 logs/audit-YYYY-MM-DD.jsonl，并从库里移除。
func TestArchiveRotateMovesOldRecords(t *testing.T) {
	s, st := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	// 用独立数据库，避免与其他测试共享内存库导致计数串味
	isoDB, err := db.Open(filepath.Join(t.TempDir(), "iso1.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer isoDB.Close()
	s.db = isoDB
	st.Get().DataDir = filepath.Join(t.TempDir(), "data")

	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	ts := yesterday + "T10:00:00Z"
	if err := s.db.InsertAudit(db.AuditEntry{TS: ts, Action: "test.old", Actor: "t"}); err != nil {
		t.Fatal(err)
	}
	today := todayUTC()
	_ = s.db.InsertAudit(db.AuditEntry{TS: today + "T01:00:00Z", Action: "test.today", Actor: "t"})

	moved, _, err := s.archiveRotate()
	if err != nil {
		t.Fatal(err)
	}
	if moved != 1 {
		t.Fatalf("应正好搬移 1 条，实际 %d", moved)
	}
	fp := s.auditFilePath(yesterday)
	b, err := os.ReadFile(fp)
	if err != nil {
		t.Fatalf("归档文件应存在：%v", err)
	}
	if !contains(string(b), "test.old") {
		t.Fatalf("归档内容异常：%s", string(b))
	}
	days, _ := s.db.AuditDaysAvailable()
	for _, d := range days {
		if d["day"] == yesterday {
			t.Fatal("昨天的记录应已从库内移除")
		}
	}
	foundToday := false
	for _, d := range days {
		if d["day"] == today {
			foundToday = true
		}
	}
	if !foundToday {
		t.Fatal("今天的记录应保留在库内")
	}
}

// 默认查询只返回当天（用户明确要求）。
func TestAuditDefaultsToToday(t *testing.T) {
	s, _ := newTestServer(t, nil)
	if s.db == nil {
		t.Skip("测试环境未启用数据库")
	}
	// 独立数据库，避免共享内存库被其他测试污染
	isoDB, err := db.Open(filepath.Join(t.TempDir(), "iso2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer isoDB.Close()
	s.db = isoDB

	today := todayUTC()
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	_ = s.db.InsertAudit(db.AuditEntry{TS: today + "T02:00:00Z", Action: "a.today"})
	_ = s.db.InsertAudit(db.AuditEntry{TS: yesterday + "T02:00:00Z", Action: "a.yesterday"})

	f := db.AuditFilter{From: dayStartTS(today), To: dayEndTS(today), Limit: 100}
	items, total, err := s.db.ListAudit(f)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("只应返回当天 1 条，实际 total=%d len=%d", total, len(items))
	}
	if items[0].Action != "a.today" {
		t.Fatalf("返回了非当天记录：%s", items[0].Action)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
