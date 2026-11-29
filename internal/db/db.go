// Package db 提供 SQLite 持久层：审计日志、终端会话、用户与登录态、Agent 版本记录。
//
// 选型说明：使用 modernc.org/sqlite（纯 Go 实现，不依赖 CGO），
// 这样同一个可执行文件可以在 Windows / Linux 上交叉编译，无需本地 C 工具链。
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动
)

// DB 是对底层连接的薄封装，额外提供迁移与便捷查询。
type DB struct {
	sql  *sql.DB
	path string
	mu   sync.Mutex
}

// Open 打开（或创建）数据库文件并执行迁移。
// 路径为空时使用内存库（测试用）。
func Open(path string) (*DB, error) {
	dsn := path
	if path == "" {
		dsn = "file::memory:?cache=shared"
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("创建数据库目录失败: %w", err)
		}
	}
	// _pragma 让每个连接都启用 WAL 与忙等待，避免多协程写冲突时直接报 database is locked
	if path != "" {
		dsn = path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"
	}
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite 单写多读：限制连接数可显著降低锁冲突
	sqlDB.SetMaxOpenConns(4)
	sqlDB.SetMaxIdleConns(4)
	sqlDB.SetConnMaxLifetime(time.Hour)
	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	d := &DB{sql: sqlDB, path: path}
	if err := d.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

// Close 关闭数据库。
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// Path 返回数据库文件路径。
func (d *DB) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// SQL 暴露底层连接，供各服务执行自定义查询。
func (d *DB) SQL() *sql.DB {
	if d == nil {
		return nil
	}
	return d.sql
}

// migrations 是顺序迁移列表：只追加，不修改已发布的条目。
var migrations = []struct {
	Name string
	SQL  string
}{
	{
		Name: "001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS audit_log (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	ts          TEXT    NOT NULL,
	actor       TEXT    NOT NULL DEFAULT '',
	action      TEXT    NOT NULL,
	target      TEXT    NOT NULL DEFAULT '',
	detail      TEXT    NOT NULL DEFAULT '',
	ip          TEXT    NOT NULL DEFAULT '',
	user_agent  TEXT    NOT NULL DEFAULT '',
	result      TEXT    NOT NULL DEFAULT 'ok',
	duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_audit_ts     ON audit_log(ts);
CREATE INDEX IF NOT EXISTS idx_audit_action ON audit_log(action);
CREATE INDEX IF NOT EXISTS idx_audit_actor  ON audit_log(actor);

CREATE TABLE IF NOT EXISTS terminal_sessions (
	id         TEXT PRIMARY KEY,
	agent_id   TEXT NOT NULL DEFAULT '',
	agent_name TEXT NOT NULL DEFAULT '',
	model      TEXT NOT NULL DEFAULT '',
	provider   TEXT NOT NULL DEFAULT '',
	dir        TEXT NOT NULL DEFAULT '',
	title      TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	ended_at   TEXT NOT NULL DEFAULT '',
	exit_code  INTEGER NOT NULL DEFAULT -1,
	bytes_out  INTEGER NOT NULL DEFAULT 0,
	user       TEXT NOT NULL DEFAULT '',
	ip         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_started ON terminal_sessions(started_at);
CREATE INDEX IF NOT EXISTS idx_sessions_agent   ON terminal_sessions(agent_id);

CREATE TABLE IF NOT EXISTS agent_versions (
	agent_id    TEXT PRIMARY KEY,
	version     TEXT NOT NULL DEFAULT '',
	manager     TEXT NOT NULL DEFAULT '',
	latest      TEXT NOT NULL DEFAULT '',
	channel     TEXT NOT NULL DEFAULT '',
	checked_at  TEXT NOT NULL DEFAULT '',
	upgraded_at TEXT NOT NULL DEFAULT '',
	note        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	username      TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	totp_secret   TEXT NOT NULL DEFAULT '',
	totp_bound_at TEXT NOT NULL DEFAULT '',
	recovery_used INTEGER NOT NULL DEFAULT 0,
	created_at    TEXT NOT NULL,
	last_login_at TEXT NOT NULL DEFAULT '',
	disabled      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS auth_sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	revoked_at TEXT NOT NULL DEFAULT '',
	ip         TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_auth_sessions_user ON auth_sessions(user_id);

CREATE TABLE IF NOT EXISTS recovery_codes (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id   INTEGER NOT NULL,
	code_hash TEXT NOT NULL,
	used_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_recovery_user ON recovery_codes(user_id);
`,
	},
	{
		// 002：账号体系增强（v2.1）
		//   must_change_password —— 首次登录/重置后强制改密
		//   display_name         —— 界面展示名
		//   last_login_ip        —— 便于「登录设备」排查
		Name: "002_auth_hardening",
		SQL: `
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN last_login_ip TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// 003：会话轮次（问题 + 反馈结果），支撑「会话历史」与「掉线继续」。
		//
		// 为什么要单独一张表而不是只存终端原始输出：
		//   - 用户需求是「问题 + 反馈结果」，需要按轮次配对，原始字节流做不到；
		//   - 轮次表可以只存摘要（截断到可读长度），避免把整个 PTY 输出灌进库；
		//   - 掉线重连时要能告诉用户「上次问到哪、答了什么」，靠轮次表最快。
		//
		// session_id 关联 terminal_sessions.id；seq 是轮次序号（从 1 递增）。
		// client_disconnected 标记该轮是否是「客户端掉线后在服务端继续完成」的，
		// 用于界面区分「你在场看到的」与「你掉线时它自己跑完的」。
		Name: "003_session_turns",
		SQL: `
CREATE TABLE IF NOT EXISTS session_turns (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id  TEXT    NOT NULL,
	seq         INTEGER NOT NULL DEFAULT 0,
	question    TEXT    NOT NULL DEFAULT '',
	answer      TEXT    NOT NULL DEFAULT '',
	started_at  TEXT    NOT NULL DEFAULT '',
	ended_at    TEXT    NOT NULL DEFAULT '',
	status      TEXT    NOT NULL DEFAULT 'done',
	detached    INTEGER NOT NULL DEFAULT 0,
	bytes_in    INTEGER NOT NULL DEFAULT 0,
	bytes_out   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_turns_session ON session_turns(session_id, seq);
CREATE INDEX IF NOT EXISTS idx_turns_started ON session_turns(started_at);
`,
	},
}

// migrate 按顺序执行未应用的迁移，记录在 schema_migrations 中。
// 迁移在事务内执行，失败则整体回滚，避免半套结构。
func (d *DB) migrate() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, err := d.sql.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name       TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("初始化迁移表失败: %w", err)
	}

	applied := map[string]bool{}
	rows, err := d.sql.Query(`SELECT name FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		applied[n] = true
	}
	rows.Close()

	for _, m := range migrations {
		if applied[m.Name] {
			continue
		}
		tx, err := d.sql.Begin()
		if err != nil {
			return err
		}
		// 分号切分语句：这些 DDL 里没有存储过程，简单切分足够
		for _, stmt := range splitStatements(m.SQL) {
			if _, err := tx.Exec(stmt); err != nil {
				// ALTER TABLE ADD COLUMN 在列已存在时会报错。
				// 这类迁移是「加列」性质，重复执行属幂等，跳过即可（不同 SQLite 版本
				// 对 IF NOT EXISTS 支持不一致，所以用错误串判断而不是依赖语法）。
				if isDuplicateColumnErr(err) {
					continue
				}
				_ = tx.Rollback()
				return fmt.Errorf("迁移 %s 失败: %w", m.Name, err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(name, applied_at) VALUES(?, ?)`,
			m.Name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// isDuplicateColumnErr 判断是否为「列已存在」类错误（ALTER TABLE ADD COLUMN 重复执行）。
func isDuplicateColumnErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "duplicate column") ||
		(strings.Contains(s, "already exists") && strings.Contains(s, "column"))
}

// splitStatements 按分号切分 SQL 脚本，忽略空白语句。
func splitStatements(script string) []string {
	parts := strings.Split(script, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// SchemaVersion 返回已应用的迁移数量，便于健康检查。
func (d *DB) SchemaVersion() int {
	if d == nil || d.sql == nil {
		return 0
	}
	var n int
	_ = d.sql.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	return n
}

// ErrNotFound 表示查询目标不存在。
var ErrNotFound = errors.New("not found")
