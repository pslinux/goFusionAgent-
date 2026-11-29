package db

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

// AuditEntry 是一条审计记录。
type AuditEntry struct {
	ID         int64  `json:"id"`
	TS         string `json:"ts"`
	Actor      string `json:"actor"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Detail     string `json:"detail"`
	IP         string `json:"ip"`
	UserAgent  string `json:"userAgent"`
	Result     string `json:"result"`
	DurationMS int64  `json:"durationMs"`
}

// AuditFilter 是审计查询条件。
type AuditFilter struct {
	Action string
	Actor  string
	Result string
	From   string
	To     string
	Q      string
	Limit  int
	Offset int
}

// InsertAudit 写入一条审计记录。失败不应影响主流程，调用方通常忽略错误。
func (d *DB) InsertAudit(e AuditEntry) error {
	if d == nil || d.sql == nil {
		return nil
	}
	if e.TS == "" {
		e.TS = time.Now().UTC().Format(time.RFC3339)
	}
	if e.Result == "" {
		e.Result = "ok"
	}
	_, err := d.sql.Exec(`INSERT INTO audit_log(ts, actor, action, target, detail, ip, user_agent, result, duration_ms)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		e.TS, e.Actor, e.Action, e.Target, e.Detail, e.IP, e.UserAgent, e.Result, e.DurationMS)
	return err
}

// ListAudit 按条件分页查询审计日志（按时间倒序）。
func (d *DB) ListAudit(f AuditFilter) ([]AuditEntry, int, error) {
	if d == nil || d.sql == nil {
		return []AuditEntry{}, 0, nil
	}
	where := []string{"1=1"}
	args := []interface{}{}
	if f.Action != "" {
		where = append(where, "action = ?")
		args = append(args, f.Action)
	}
	if f.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, f.Actor)
	}
	if f.Result != "" {
		where = append(where, "result = ?")
		args = append(args, f.Result)
	}
	if f.From != "" {
		where = append(where, "ts >= ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "ts <= ?")
		args = append(args, f.To)
	}
	if f.Q != "" {
		where = append(where, "(action LIKE ? OR target LIKE ? OR detail LIKE ?)")
		like := "%" + f.Q + "%"
		args = append(args, like, like, like)
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := d.sql.QueryRow("SELECT COUNT(*) FROM audit_log WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	q := "SELECT id, ts, actor, action, target, detail, ip, user_agent, result, duration_ms FROM audit_log WHERE " +
		cond + " ORDER BY id DESC LIMIT ? OFFSET ?"
	rows, err := d.sql.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]AuditEntry, 0, limit)
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Target, &e.Detail,
			&e.IP, &e.UserAgent, &e.Result, &e.DurationMS); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// AuditActions 返回出现过的动作类型及数量，供前端筛选下拉使用。
func (d *DB) AuditActions() ([]map[string]interface{}, error) {
	if d == nil || d.sql == nil {
		return []map[string]interface{}{}, nil
	}
	rows, err := d.sql.Query(`SELECT action, COUNT(*) FROM audit_log GROUP BY action ORDER BY COUNT(*) DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]interface{}{}
	for rows.Next() {
		var a string
		var n int
		if err := rows.Scan(&a, &n); err != nil {
			return nil, err
		}
		out = append(out, map[string]interface{}{"action": a, "count": n})
	}
	return out, rows.Err()
}

// PurgeAudit 删除早于 before 的审计记录，返回删除条数（用于保留期策略）。
func (d *DB) PurgeAudit(before string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	res, err := d.sql.Exec(`DELETE FROM audit_log WHERE ts < ?`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AuditDaysBefore 返回库内早于 day（YYYY-MM-DD）的所有日期（升序）。
// 用于归档：把这些日期的记录搬到 logs/。
func (d *DB) AuditDaysBefore(day string) ([]string, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	// ts 存的是 RFC3339（UTC），前 10 位即日期
	rows, err := d.sql.Query(
		`SELECT DISTINCT substr(ts, 1, 10) AS d FROM audit_log WHERE substr(ts, 1, 10) < ? ORDER BY d`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AuditByDay 取某一天的全部记录（按 id 升序，保证归档顺序稳定）。
func (d *DB) AuditByDay(day string) ([]AuditEntry, error) {
	if d == nil || d.sql == nil {
		return nil, nil
	}
	rows, err := d.sql.Query(
		`SELECT id, ts, actor, action, target, detail, ip, user_agent, result, duration_ms
		 FROM audit_log WHERE substr(ts, 1, 10) = ? ORDER BY id ASC`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Target, &e.Detail,
			&e.IP, &e.UserAgent, &e.Result, &e.DurationMS); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteAuditByDay 删除某一天的全部记录，返回删除条数。
// 只有归档写盘成功后才应调用，避免丢日志。
func (d *DB) DeleteAuditByDay(day string) (int64, error) {
	if d == nil || d.sql == nil {
		return 0, nil
	}
	res, err := d.sql.Exec(`DELETE FROM audit_log WHERE substr(ts, 1, 10) = ?`, day)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AuditDaysAvailable 返回库内存在记录的日期（倒序），供前端「可选范围」。
func (d *DB) AuditDaysAvailable() ([]map[string]interface{}, error) {
	if d == nil || d.sql == nil {
		return []map[string]interface{}{}, nil
	}
	rows, err := d.sql.Query(
		`SELECT substr(ts, 1, 10) AS d, COUNT(*) FROM audit_log GROUP BY d ORDER BY d DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]interface{}{}
	for rows.Next() {
		var day string
		var n int
		if err := rows.Scan(&day, &n); err != nil {
			return nil, err
		}
		out = append(out, map[string]interface{}{"day": day, "count": n})
	}
	return out, rows.Err()
}

// TerminalSession 是一个终端会话的持久化记录。
type TerminalSession struct {
	ID        string `json:"id"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Model     string `json:"model"`
	Provider  string `json:"provider"`
	Dir       string `json:"dir"`
	Title     string `json:"title"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
	ExitCode  int    `json:"exitCode"`
	BytesOut  int64  `json:"bytesOut"`
	User      string `json:"user"`
	IP        string `json:"ip"`
}

// UpsertSessionStart 记录终端会话开始。
func (d *DB) UpsertSessionStart(s TerminalSession) error {
	if d == nil || d.sql == nil {
		return nil
	}
	if s.StartedAt == "" {
		s.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := d.sql.Exec(`INSERT INTO terminal_sessions(id, agent_id, agent_name, model, provider, dir, title, started_at, user, ip)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			agent_id=excluded.agent_id, agent_name=excluded.agent_name, model=excluded.model,
			provider=excluded.provider, dir=excluded.dir, title=excluded.title,
			started_at=excluded.started_at, user=excluded.user, ip=excluded.ip`,
		s.ID, s.AgentID, s.AgentName, s.Model, s.Provider, s.Dir, s.Title, s.StartedAt, s.User, s.IP)
	return err
}

// CloseSession 记录终端会话结束。
func (d *DB) CloseSession(id string, exitCode int, bytesOut int64) error {
	if d == nil || d.sql == nil || id == "" {
		return nil
	}
	_, err := d.sql.Exec(`UPDATE terminal_sessions SET ended_at=?, exit_code=?, bytes_out=?
		WHERE id=?`, time.Now().UTC().Format(time.RFC3339), exitCode, bytesOut, id)
	return err
}

// ListSessions 分页查询终端会话历史。
func (d *DB) ListSessions(agentID, q string, limit, offset int) ([]TerminalSession, int, error) {
	if d == nil || d.sql == nil {
		return []TerminalSession{}, 0, nil
	}
	where := []string{"1=1"}
	args := []interface{}{}
	if agentID != "" {
		where = append(where, "agent_id = ?")
		args = append(args, agentID)
	}
	if q != "" {
		where = append(where, "(title LIKE ? OR dir LIKE ? OR agent_name LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := d.sql.QueryRow("SELECT COUNT(*) FROM terminal_sessions WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := d.sql.Query(`SELECT id, agent_id, agent_name, model, provider, dir, title, started_at,
		ended_at, exit_code, bytes_out, user, ip FROM terminal_sessions WHERE `+cond+
		` ORDER BY started_at DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]TerminalSession, 0, limit)
	for rows.Next() {
		var s TerminalSession
		if err := rows.Scan(&s.ID, &s.AgentID, &s.AgentName, &s.Model, &s.Provider, &s.Dir,
			&s.Title, &s.StartedAt, &s.EndedAt, &s.ExitCode, &s.BytesOut, &s.User, &s.IP); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

// GetSession 查询单个终端会话。
func (d *DB) GetSession(id string) (TerminalSession, error) {
	var s TerminalSession
	if d == nil || d.sql == nil {
		return s, ErrNotFound
	}
	err := d.sql.QueryRow(`SELECT id, agent_id, agent_name, model, provider, dir, title, started_at,
		ended_at, exit_code, bytes_out, user, ip FROM terminal_sessions WHERE id=?`, id).
		Scan(&s.ID, &s.AgentID, &s.AgentName, &s.Model, &s.Provider, &s.Dir,
			&s.Title, &s.StartedAt, &s.EndedAt, &s.ExitCode, &s.BytesOut, &s.User, &s.IP)
	if err == sql.ErrNoRows {
		return s, ErrNotFound
	}
	return s, err
}

// AgentVersion 是某个 Agent 的版本探测/升级记录。
type AgentVersion struct {
	AgentID    string `json:"agentId"`
	Version    string `json:"version"`
	Manager    string `json:"manager"`
	Latest     string `json:"latest"`
	Channel    string `json:"channel"`
	CheckedAt  string `json:"checkedAt"`
	UpgradedAt string `json:"upgradedAt"`
	Note       string `json:"note"`
}

// SaveAgentVersion 写入/更新 Agent 版本记录。
func (d *DB) SaveAgentVersion(v AgentVersion) error {
	if d == nil || d.sql == nil || v.AgentID == "" {
		return nil
	}
	_, err := d.sql.Exec(`INSERT INTO agent_versions(agent_id, version, manager, latest, channel, checked_at, upgraded_at, note)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(agent_id) DO UPDATE SET
			version=excluded.version, manager=excluded.manager, latest=excluded.latest,
			channel=excluded.channel, checked_at=excluded.checked_at,
			upgraded_at=CASE WHEN excluded.upgraded_at<>'' THEN excluded.upgraded_at ELSE agent_versions.upgraded_at END,
			note=excluded.note`,
		v.AgentID, v.Version, v.Manager, v.Latest, v.Channel, v.CheckedAt, v.UpgradedAt, v.Note)
	return err
}

// GetAgentVersion 读取 Agent 版本记录。
func (d *DB) GetAgentVersion(id string) (AgentVersion, error) {
	var v AgentVersion
	if d == nil || d.sql == nil {
		return v, ErrNotFound
	}
	err := d.sql.QueryRow(`SELECT agent_id, version, manager, latest, channel, checked_at, upgraded_at, note
		FROM agent_versions WHERE agent_id=?`, id).
		Scan(&v.AgentID, &v.Version, &v.Manager, &v.Latest, &v.Channel, &v.CheckedAt, &v.UpgradedAt, &v.Note)
	if err == sql.ErrNoRows {
		return v, ErrNotFound
	}
	return v, err
}

// ListAgentVersions 返回全部版本记录。
func (d *DB) ListAgentVersions() ([]AgentVersion, error) {
	if d == nil || d.sql == nil {
		return []AgentVersion{}, nil
	}
	rows, err := d.sql.Query(`SELECT agent_id, version, manager, latest, channel, checked_at, upgraded_at, note FROM agent_versions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentVersion{}
	for rows.Next() {
		var v AgentVersion
		if err := rows.Scan(&v.AgentID, &v.Version, &v.Manager, &v.Latest, &v.Channel, &v.CheckedAt, &v.UpgradedAt, &v.Note); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetSetting / SetSetting 是简单的键值配置（存少量 UI 偏好或标记）。
func (d *DB) GetSetting(key string) (string, bool) {
	if d == nil || d.sql == nil {
		return "", false
	}
	var v string
	if err := d.sql.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

// SetSetting 写入键值配置。
func (d *DB) SetSetting(key, value string) error {
	if d == nil || d.sql == nil {
		return nil
	}
	_, err := d.sql.Exec(`INSERT INTO settings(key, value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Stats 返回数据库体量与关键计数，用于健康检查面板。
func (d *DB) Stats() map[string]interface{} {
	out := map[string]interface{}{"path": d.Path(), "schemaVersion": d.SchemaVersion()}
	if d == nil || d.sql == nil {
		return out
	}
	counts := map[string]int{}
	for _, t := range []string{"audit_log", "terminal_sessions", "users", "auth_sessions", "agent_versions"} {
		var n int
		if err := d.sql.QueryRow("SELECT COUNT(*) FROM " + t).Scan(&n); err == nil {
			counts[t] = n
		}
	}
	out["counts"] = counts
	if fi, err := statFile(d.Path()); err == nil {
		out["sizeBytes"] = fi
	}
	return out
}

// statFile 返回文件大小（路径为空或不存在时返回 0）。
func statFile(path string) (int64, error) {
	if path == "" {
		return 0, fmt.Errorf("no path")
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}
