// 会话轮次（问题 + 反馈结果）的持久化。
//
// 设计取舍：
//   - 只存**摘要**（question/answer 各自截断到可读长度），不存整段 PTY 字节流。
//     原始输出已经通过 backlog 在内存里回放，落库的目的是「事后回看与续接」，
//     不需要逐字节保存（否则一天几百个会话就能把库撑大）。
//   - seq 由调用方按会话递增，便于「从第 N 轮继续」。
package db

import (
	"database/sql"
	"strings"
	"time"
)

// SessionTurn 是一轮「用户输入 → Agent 反馈」。
type SessionTurn struct {
	ID        int64  `json:"id"`
	SessionID string `json:"sessionId"`
	Seq       int    `json:"seq"`
	Question  string `json:"question"`
	Answer    string `json:"answer"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
	Status    string `json:"status"` // running / done / interrupted
	Detached  bool   `json:"detached"`
	BytesIn   int64  `json:"bytesIn"`
	BytesOut  int64  `json:"bytesOut"`
}

// maxTurnText 限制单字段长度，避免超长输出把库撑大。
const maxTurnText = 8000

func clip(s string) string {
	if len(s) <= maxTurnText {
		return s
	}
	return s[:maxTurnText] + "…(已截断)"
}

// StartTurn 开始一轮，返回轮次 ID。
func (d *DB) StartTurn(sessionID string, seq int, question string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	res, err := d.sql.Exec(
		`INSERT INTO session_turns(session_id, seq, question, started_at, status)
		 VALUES(?,?,?,?,?)`,
		sessionID, seq, clip(question), time.Now().UTC().Format(time.RFC3339), "running")
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishTurn 结束一轮，写入反馈结果。
func (d *DB) FinishTurn(id int64, answer string, status string, detached bool) error {
	if d == nil || d.sql == nil || id == 0 {
		return nil
	}
	if status == "" {
		status = "done"
	}
	_, err := d.sql.Exec(
		`UPDATE session_turns SET answer=?, ended_at=?, status=?, detached=? WHERE id=?`,
		clip(answer), time.Now().UTC().Format(time.RFC3339), status, boolToInt(detached), id)
	return err
}

// AppendTurnAnswer 在流式过程中追加反馈片段（用于长回答，避免只在结束时写一次）。
func (d *DB) AppendTurnAnswer(id int64, chunk string) error {
	if d == nil || d.sql == nil || id == 0 || chunk == "" {
		return nil
	}
	// 用 SQL 侧拼接，避免「读-改-写」竞态
	_, err := d.sql.Exec(
		`UPDATE session_turns
		 SET answer = CASE WHEN length(answer) >= ? THEN answer ELSE answer || ? END
		 WHERE id=?`, maxTurnText, chunk, id)
	return err
}

// NextTurnSeq 返回该会话下一个轮次序号。
func (d *DB) NextTurnSeq(sessionID string) (int, error) {
	if d == nil || d.sql == nil {
		return 1, nil
	}
	var n sql.NullInt64
	err := d.sql.QueryRow(`SELECT MAX(seq) FROM session_turns WHERE session_id=?`, sessionID).Scan(&n)
	if err != nil {
		return 1, err
	}
	if !n.Valid {
		return 1, nil
	}
	return int(n.Int64) + 1, nil
}

// ListTurns 分页列出某会话的轮次（按 seq 升序）。
func (d *DB) ListTurns(sessionID string, limit, offset int) ([]SessionTurn, int, error) {
	if d == nil || d.sql == nil {
		return []SessionTurn{}, 0, nil
	}
	var total int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM session_turns WHERE session_id=?`, sessionID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := d.sql.Query(
		`SELECT id, session_id, seq, question, answer, started_at, ended_at, status, detached, bytes_in, bytes_out
		 FROM session_turns WHERE session_id=? ORDER BY seq ASC LIMIT ? OFFSET ?`,
		sessionID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]SessionTurn, 0, limit)
	for rows.Next() {
		var t SessionTurn
		var det int
		if err := rows.Scan(&t.ID, &t.SessionID, &t.Seq, &t.Question, &t.Answer,
			&t.StartedAt, &t.EndedAt, &t.Status, &det, &t.BytesIn, &t.BytesOut); err != nil {
			return nil, 0, err
		}
		t.Detached = det != 0
		out = append(out, t)
	}
	return out, total, rows.Err()
}

// SearchTurns 按关键词搜索某会话（或全部会话）的问题与回答。
func (d *DB) SearchTurns(sessionID, q string, limit int) ([]SessionTurn, error) {
	if d == nil || d.sql == nil {
		return []SessionTurn{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"1=1"}
	args := []interface{}{}
	if sessionID != "" {
		where = append(where, "session_id = ?")
		args = append(args, sessionID)
	}
	if q != "" {
		where = append(where, "(question LIKE ? OR answer LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	rows, err := d.sql.Query(
		`SELECT id, session_id, seq, question, answer, started_at, ended_at, status, detached, bytes_in, bytes_out
		 FROM session_turns WHERE `+strings.Join(where, " AND ")+
			` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionTurn
	for rows.Next() {
		var t SessionTurn
		var det int
		if err := rows.Scan(&t.ID, &t.SessionID, &t.Seq, &t.Question, &t.Answer,
			&t.StartedAt, &t.EndedAt, &t.Status, &det, &t.BytesIn, &t.BytesOut); err != nil {
			return nil, err
		}
		t.Detached = det != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

// MarkSessionTurnsInterrupted 在服务重启时把「running」的轮次标记为中断，
// 避免界面永远显示「进行中」。
func (d *DB) MarkSessionTurnsInterrupted() (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	res, err := d.sql.Exec(
		`UPDATE session_turns SET status='interrupted', ended_at=? WHERE status='running'`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
