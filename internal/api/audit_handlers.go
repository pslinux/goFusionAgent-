package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"fusionagent/internal/db"
)

// jsonDetail 把审计明细序列化成紧凑 JSON；失败返回空串。
func jsonDetail(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(b)
	if len(s) > 4000 {
		s = s[:4000] + "…"
	}
	return s
}

// handleAudit 查询审计日志。
//
// 默认行为：**只返回当天**（用户需求）。
//   - 不带参数         → 自动收敛到「今天（UTC）」
//   - scope=archive    → 只查 logs/ 归档
//   - from/to（YYYY-MM-DD）→ 按范围合并「库 + 归档」
//
// 默认路径不全表扫；历史回溯按需指定范围。
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"items": []interface{}{}, "total": 0, "db": false})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	scope := q.Get("scope")
	from := q.Get("from")
	to := q.Get("to")

	effFrom, effTo, scopeOut := from, to, scope
	if scope == "" && from == "" && to == "" {
		today := todayUTC()
		effFrom, effTo, scopeOut = today, today, "today"
	}

	filter := db.AuditFilter{
		Action: q.Get("action"),
		Actor:  q.Get("actor"),
		Result: q.Get("result"),
		Q:      q.Get("q"),
		Limit:  limit,
		Offset: 0, // 合并后统一在内存分页
	}

	// 只查归档
	if scopeOut == "archive" {
		items := s.queryArchive(effFrom, effTo, filter)
		total := len(items)
		writeJSON(w, 200, map[string]interface{}{
			"items": paginateAudit(items, limit, offset), "total": total,
			"limit": limit, "offset": offset,
			"scope": "archive", "from": effFrom, "to": effTo,
		})
		return
	}

	// 范围查询（跨多天）：库 + 归档合并
	if from != "" || to != "" {
		filter.From = dayStartTS(effFrom)
		filter.To = dayEndTS(effTo)
		filter.Limit = 500
		dbItems, _, err := s.db.ListAudit(filter)
		if err != nil {
			writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
			return
		}
		merged := append(dbItems, s.queryArchive(effFrom, effTo, filter)...)
		merged = sortAndDedupAudit(merged)
		writeJSON(w, 200, map[string]interface{}{
			"items": paginateAudit(merged, limit, offset), "total": len(merged),
			"limit": limit, "offset": offset,
			"scope": scopeOut, "from": effFrom, "to": effTo,
		})
		return
	}

	// 单日（默认当天）：走库索引
	filter.From = dayStartTS(effFrom)
	filter.To = dayEndTS(effTo)
	filter.Offset = offset
	items, total, err := s.db.ListAudit(filter)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"items": items, "total": total, "limit": limit, "offset": offset,
		"scope": scopeOut, "from": effFrom, "to": effTo,
	})
}

// handleAuditActions 返回动作类型聚合，供筛选下拉使用。
func (s *Server) handleAuditActions(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"items": []interface{}{}})
		return
	}
	items, err := s.db.AuditActions()
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"items": items})
}

// handleAuditPurge 定期清理审计（保留期策略）。POST /api/audit/purge {"days":30}
func (s *Server) handleAuditPurge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"ok": true, "deleted": 0})
		return
	}
	var body struct {
		Days int `json:"days"`
	}
	_ = decodeBody(r, &body)
	if body.Days <= 0 {
		body.Days = AuditRetentionDays
	}
	cut := time.Now().UTC().AddDate(0, 0, -body.Days).Format(time.RFC3339)
	n, err := s.db.PurgeAudit(cut)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	s.auditReq(r, "audit.purge", "", map[string]interface{}{"days": body.Days, "deleted": n}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{"ok": true, "deleted": n, "before": cut})
}

// handleAuditDays 返回「可查询的日期范围」：库内日期 + 归档日期。
// GET /api/audit/days
func (s *Server) handleAuditDays(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	live := []map[string]interface{}{}
	if s.db != nil {
		if items, err := s.db.AuditDaysAvailable(); err == nil {
			live = items
		}
	}
	writeJSON(w, 200, map[string]interface{}{
		"live":          live, // 库内（通常只有最近 1 天）
		"archived":      s.listAuditFiles(),
		"today":         todayUTC(),
		"retentionDays": AuditRetentionDays,
		"archiveDir":    s.auditArchiveDir(),
	})
}

// handleAuditRotate 手动触发归档（便于测试与运维即时整理）。
// POST /api/audit/rotate
func (s *Server) handleAuditRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	moved, removed, err := s.archiveRotate()
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	s.auditReq(r, "audit.rotate", "", map[string]interface{}{
		"moved": moved, "removedFiles": removed, "retentionDays": AuditRetentionDays,
	}, "ok", 0)
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "moved": moved, "removedFiles": removed,
		"retentionDays": AuditRetentionDays, "archiveDir": s.auditArchiveDir(),
	})
}

// dayStartTS 把 YYYY-MM-DD 转成当天 00:00:00Z 的 RFC3339。
func dayStartTS(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// dayEndTS 把 YYYY-MM-DD 转成当天 23:59:59Z 的 RFC3339（含当天全部）。
func dayEndTS(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return ""
	}
	return t.Add(24*time.Hour - time.Second).Format(time.RFC3339)
}

// queryArchive 从 logs/ 读指定范围的归档记录并做同样的过滤。
func (s *Server) queryArchive(from, to string, f db.AuditFilter) []db.AuditEntry {
	if from == "" || to == "" {
		return nil
	}
	t0, err1 := time.Parse("2006-01-02", from)
	t1, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil {
		return nil
	}
	var out []db.AuditEntry
	for d := t0; !d.After(t1); d = d.AddDate(0, 0, 1) {
		rows, err := s.readAuditFile(d.Format("2006-01-02"))
		if err != nil {
			continue
		}
		for _, e := range rows {
			if auditMatch(e, f) {
				out = append(out, e)
			}
		}
	}
	return out
}

// auditMatch 复刻库内过滤语义（action/actor/result/q）。
func auditMatch(e db.AuditEntry, f db.AuditFilter) bool {
	if f.Action != "" && e.Action != f.Action {
		return false
	}
	if f.Actor != "" && e.Actor != f.Actor {
		return false
	}
	if f.Result != "" && e.Result != f.Result {
		return false
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		if !strings.Contains(strings.ToLower(e.Action), q) &&
			!strings.Contains(strings.ToLower(e.Target), q) &&
			!strings.Contains(strings.ToLower(e.Detail), q) {
			return false
		}
	}
	return true
}

// sortAndDedupAudit 按时间倒序合并、按 (ts,action,target) 去重（库与归档边界可能重叠）。
func sortAndDedupAudit(in []db.AuditEntry) []db.AuditEntry {
	seen := map[string]bool{}
	out := make([]db.AuditEntry, 0, len(in))
	for _, e := range in {
		key := fmt.Sprintf("%s|%s|%s", e.TS, e.Action, e.Target)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS > out[j].TS })
	return out
}

// paginateAudit 在内存里分页。
func paginateAudit(in []db.AuditEntry, limit, offset int) []db.AuditEntry {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(in) {
		return []db.AuditEntry{}
	}
	end := offset + limit
	if end > len(in) {
		end = len(in)
	}
	return in[offset:end]
}

// handleSessions 查询终端会话历史。
// 带 withTurns=1 时附带轮次数与最后一轮摘要（问题 + 反馈结果）。
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"items": []interface{}{}, "total": 0})
		return
	}
	if r.URL.Query().Get("withTurns") == "1" || r.URL.Query().Get("withTurns") == "true" {
		s.handleSessionsWithTurns(w, r)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	items, total, err := s.db.ListSessions(q.Get("agentId"), q.Get("q"), limit, offset)
	if err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"items": items, "total": total})
}

// handleSessionItem 查询单个会话明细，并支持子路径：
//
//	GET  /api/sessions/:id          会话基本信息
//	GET  /api/sessions/:id/turns    轮次（问题 + 反馈结果）
//	POST /api/sessions/:id/resume   续接该会话
func (s *Server) handleSessionItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
	if rest == "" {
		writeJSON(w, 400, map[string]interface{}{"error": "缺少会话 id"})
		return
	}
	// 拆子路径
	parts := strings.SplitN(rest, "/", 2)
	id := parts[0]
	sub := ""
	if len(parts) == 2 {
		sub = parts[1]
	}

	switch sub {
	case "turns":
		s.handleSessionTurns(w, r, id)
		return
	case "resume":
		s.handleSessionResume(w, r, id)
		return
	case "":
		// 落到下面的基本信息
	default:
		writeJSON(w, 404, map[string]interface{}{"error": "未知子路径: " + sub})
		return
	}

	if s.db == nil {
		writeJSON(w, 404, map[string]interface{}{"error": "数据库未启用"})
		return
	}
	item, err := s.db.GetSession(id)
	if err != nil {
		writeJSON(w, 404, map[string]interface{}{"error": "会话不存在"})
		return
	}
	writeJSON(w, 200, item)
}

// handleDBStats 返回数据库统计，用于「系统状态」页。
func (s *Server) handleDBStats(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, 200, map[string]interface{}{"enabled": false})
		return
	}
	st := s.db.Stats()
	st["enabled"] = true
	writeJSON(w, 200, st)
}
