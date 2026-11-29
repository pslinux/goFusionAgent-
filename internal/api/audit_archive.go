// 审计日志的按日分片与归档。
//
// 设计目标（用户需求）：
//  1. 按日期存储 —— 每天一个文件，便于直接查看/备份
//  2. 默认只显示当天 —— 查询默认加「今天」的时间窗，不再全表扫
//  3. 历史进 logs/ 并保留 15 天 —— 跨日的记录从库里搬到 logs/audit-YYYY-MM-DD.jsonl
//  4. 按需查历史 —— 指定日期范围时可从归档文件读回
//
// 为什么「当天留库、历史归档」而不是全放文件：
//   - SQLite 有索引，当天的高频查询（分页/筛选/聚合）走库最快；
//   - 历史日志只做「按范围回看」，顺序读 JSONL 足够，且不占库体积；
//   - 归档是**移动**而非复制，避免同一条日志在两处各存一份导致对不上。
package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fusionagent/internal/db"
)

// AuditRetentionDays 是归档文件的保留天数。
const AuditRetentionDays = 15

// auditArchiveDir 返回归档目录（相对 ExportsDir 的兄弟目录 logs/）。
func (s *Server) auditArchiveDir() string {
	cfg := s.store.Get()
	base := cfg.DataDir
	if base == "" {
		base = "data"
	}
	// 放在数据目录同级的 logs/，便于运维区分「导出」与「日志」
	return filepath.Join(filepath.Dir(base), "logs")
}

// auditFilePath 返回某一天的归档文件路径。
func (s *Server) auditFilePath(day string) string {
	return filepath.Join(s.auditArchiveDir(), "audit-"+day+".jsonl")
}

// todayUTC 返回当前 UTC 日期（与库内 ts 的存储格式一致）。
func todayUTC() string {
	return time.Now().UTC().Format("2006-01-02")
}

// dayRange 把「YYYY-MM-DD」转成库内可比较的 ts 区间 [start, end)。
func dayRange(day string) (string, string) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return "", ""
	}
	start := t.Format(time.RFC3339)
	end := t.Add(24 * time.Hour).Format(time.RFC3339)
	return start, end
}

// archiveRotate 把「今天之前」的审计记录从库里搬到 logs/audit-<date>.jsonl，
// 然后清理超过保留期的归档文件。返回 (归档条数, 删除文件数, 错误)。
//
// 幂等：可以反复调用。已经归档过的日期不会再产生记录（库里已没有）。
func (s *Server) archiveRotate() (int, int, error) {
	if s.db == nil {
		return 0, 0, nil
	}
	today := todayUTC()
	// 取所有早于今天的日期
	days, err := s.db.AuditDaysBefore(today)
	if err != nil {
		return 0, 0, err
	}
	total := 0
	for _, day := range days {
		rows, err := s.db.AuditByDay(day)
		if err != nil {
			return total, 0, err
		}
		if len(rows) == 0 {
			continue
		}
		if err := s.appendAuditFile(day, rows); err != nil {
			return total, 0, fmt.Errorf("写入归档 %s 失败: %w", day, err)
		}
		// 只有写盘成功后才从库里删除，避免丢日志
		n, err := s.db.DeleteAuditByDay(day)
		if err != nil {
			return total, 0, err
		}
		total += int(n)
	}
	removed := s.pruneAuditFiles()
	return total, removed, nil
}

// appendAuditFile 把记录追加写入对应日期的 JSONL 文件。
func (s *Server) appendAuditFile(day string, rows []db.AuditEntry) error {
	dir := s.auditArchiveDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.auditFilePath(day), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			continue
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return w.Flush()
}

// pruneAuditFiles 删除超过保留期的归档文件，返回删除个数。
func (s *Server) pruneAuditFiles() int {
	dir := s.auditArchiveDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -AuditRetentionDays)
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "audit-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "audit-"), ".jsonl")
		t, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		if t.Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, name)); err == nil {
				removed++
			}
		}
	}
	return removed
}

// listAuditFiles 返回保留期内的归档日期（倒序），供前端「可选范围」下拉。
func (s *Server) listAuditFiles() []map[string]interface{} {
	dir := s.auditArchiveDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []map[string]interface{}{}
	}
	type item struct {
		Day   string
		Count int
		Size  int64
	}
	var list []item
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "audit-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "audit-"), ".jsonl")
		info, err := e.Info()
		if err != nil {
			continue
		}
		n := 0
		if f, err := os.Open(filepath.Join(dir, name)); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			for sc.Scan() {
				if strings.TrimSpace(sc.Text()) != "" {
					n++
				}
			}
			f.Close()
		}
		list = append(list, item{Day: day, Count: n, Size: info.Size()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Day > list[j].Day })
	out := make([]map[string]interface{}, 0, len(list))
	for _, it := range list {
		out = append(out, map[string]interface{}{
			"day": it.Day, "count": it.Count, "size": it.Size,
			"file": "logs/audit-" + it.Day + ".jsonl",
		})
	}
	return out
}

// readAuditFile 读取某天的归档记录（可按需再过滤）。
func (s *Server) readAuditFile(day string) ([]db.AuditEntry, error) {
	f, err := os.Open(s.auditFilePath(day))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []db.AuditEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e db.AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue // 跳过坏行，不因一行损坏丢掉整天的日志
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// startAuditRotation 每天零点触发一次归档（启动时也先跑一次，处理跨夜停机）。
func (s *Server) startAuditRotation() {
	// 启动时把上次进程遗留的「进行中」轮次标为中断，
	// 否则界面会永远显示「进行中」（进程已死，不会再有结果）。
	if s.db != nil {
		if n, err := s.db.MarkSessionTurnsInterrupted(); err == nil && n > 0 {
			fmt.Printf("会话轮次：%d 条未完成的轮次已标记为中断\n", n)
		}
	}
	go func() {
		// 启动即归档一次：服务可能在跨日后才启动
		if n, r, err := s.archiveRotate(); err == nil && (n > 0 || r > 0) {
			fmt.Printf("审计归档：搬移 %d 条到 logs/，清理 %d 个过期文件（保留 %d 天）\n",
				n, r, AuditRetentionDays)
		}
		for {
			now := time.Now()
			next := time.Date(now.Year(), now.Month(), now.Day(), 0, 5, 0, 0, now.Location()).Add(24 * time.Hour)
			time.Sleep(time.Until(next))
			if n, r, err := s.archiveRotate(); err != nil {
				fmt.Printf("审计归档失败：%v\n", err)
			} else if n > 0 || r > 0 {
				fmt.Printf("审计归档：搬移 %d 条到 logs/，清理 %d 个过期文件\n", n, r)
			}
		}
	}()
}
