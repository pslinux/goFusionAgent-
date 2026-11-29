package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// strArg 取字符串参数。
func strArg(args map[string]any, k string) string {
	if v, ok := args[k].(string); ok {
		return v
	}
	return ""
}

// intArg 取整数参数。
func intArg(args map[string]any, k string, def int) int {
	switch v := args[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func boolArg(args map[string]any, k string, def bool) bool {
	if v, ok := args[k].(bool); ok {
		return v
	}
	return def
}

// builtinToolNames 是内置工具名清单（唯一来源）。
//
// 为什么单独抽出来：文档与面板都要说「19 类工具」，
// 而 ToolDefs() 需要 Runtime 实例（会带上 MCP 动态工具、随模式变化）。
// 把「内置清单」独立出来，就能在不构造 Runtime 的情况下核对数量
// ——文档数字漂移过一次（写了 19 但清单过期），靠这个函数可以自动发现。
var builtinToolNames = []string{
	"read_file", "write_file", "edit_file", "multi_edit", "apply_patch",
	"list_dir", "glob", "grep", "run_command",
	"task_list", "task_output", "task_kill",
	"todo_write", "todo_read",
	"update_steps", "step_read",
	"skill_list", "skill_view",
	"web_fetch", "web_search", "task_agent",
	"run_workflow",
}

// BuiltinToolNames 返回内置工具名（副本，调用方可随意改）。
func BuiltinToolNames() []string {
	out := make([]string, len(builtinToolNames))
	copy(out, builtinToolNames)
	return out
}

// BuiltinToolCount 返回内置工具类数（文档「19 类工具」的机器来源）。
func BuiltinToolCount() int { return len(builtinToolNames) }

// ToolDefs 返回当前运行时可见的工具集（随模式/配置变化）。
func (rt *Runtime) ToolDefs() []ToolDef {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	obj := func(props map[string]any, required ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			m["required"] = required
		}
		return m
	}
	defs := []ToolDef{
		{Name: "read_file", Description: "读取文本文件（带行号，支持行窗口，默认最多 2000 行）", Parameters: obj(map[string]any{
			"path":  str("文件路径（相对工作目录或绝对路径）"),
			"start": map[string]any{"type": "integer", "description": "起始行，从 1 开始"},
			"end":   map[string]any{"type": "integer", "description": "结束行（含）"},
		}, "path")},
		{Name: "write_file", Description: "创建或覆盖文件（覆盖前自动留 .bak）。append=true 时追加到末尾并沿用原换行风格", Parameters: obj(map[string]any{
			"path":    str("文件路径"),
			"content": str("完整内容"),
			"append":  map[string]any{"type": "boolean", "description": "是否追加而非覆盖"},
		}, "path", "content")},
		{Name: "edit_file", Description: "精确替换文件中的一段文本（old_string 必须唯一）。自动兼容 CRLF", Parameters: obj(map[string]any{
			"path":        str("文件路径"),
			"old_string":  str("要替换的原文本（需与文件内容逐字符一致，含缩进）"),
			"new_string":  str("替换后的文本"),
			"replace_all": map[string]any{"type": "boolean", "description": "是否替换全部出现"},
		}, "path", "old_string", "new_string")},
		{Name: "multi_edit", Description: "对同一文件按顺序做多处替换；任一处失败则整体不写入", Parameters: obj(map[string]any{
			"path": str("文件路径"),
			"edits": map[string]any{
				"type": "array",
				"items": obj(map[string]any{
					"old_string":  str("原文本"),
					"new_string":  str("新文本"),
					"replace_all": map[string]any{"type": "boolean"},
				}, "old_string", "new_string"),
			},
		}, "path", "edits")},
		{Name: "list_dir", Description: "列出目录内容（目录以 / 结尾）", Parameters: obj(map[string]any{
			"path": str("目录路径，省略为工作目录"),
		})},
		{Name: "glob", Description: "按文件名模式查找文件，支持 ** 递归（如 **/*.go）", Parameters: obj(map[string]any{
			"path":    str("搜索根目录"),
			"pattern": str("文件名模式，如 *.go 或 **/*.ts"),
		}, "pattern")},
		{Name: "grep", Description: "在目录内按正则搜索文件内容，返回 文件:行:内容", Parameters: obj(map[string]any{
			"pattern": str("正则表达式"),
			"path":    str("搜索目录"),
			"glob":    str("文件名过滤，如 *.go"),
			"context": map[string]any{"type": "integer", "description": "上下文行数，默认 0"},
			"limit":   map[string]any{"type": "integer", "description": "最多条数，默认 200"},
		}, "pattern")},
		{Name: "run_command", Description: "执行 shell 命令并返回输出。长命令可用 run_in_background=true 转后台任务", Parameters: obj(map[string]any{
			"command":           str("命令"),
			"timeout":           map[string]any{"type": "integer", "description": "超时秒数，默认 60，最大 600"},
			"run_in_background": map[string]any{"type": "boolean", "description": "是否转后台运行"},
		}, "command")},
		{Name: "task_list", Description: "列出后台任务及其状态", Parameters: obj(map[string]any{})},
		{Name: "task_output", Description: "读取后台任务的累计输出（可等待其完成）", Parameters: obj(map[string]any{
			"id":    str("任务 ID"),
			"wait":  map[string]any{"type": "boolean", "description": "是否等待任务结束（默认 true）"},
			"lines": map[string]any{"type": "integer", "description": "只看末尾 N 行"},
		}, "id")},
		{Name: "task_kill", Description: "终止一个后台任务", Parameters: obj(map[string]any{
			"id": str("任务 ID"),
		}, "id")},
		{Name: "todo_write", Description: "写入/更新任务清单（用于长任务分步推进，覆盖式）", Parameters: obj(map[string]any{
			"items": map[string]any{
				"type": "array",
				"items": obj(map[string]any{
					"text":   str("任务描述"),
					"status": str("pending | in_progress | done"),
				}, "text"),
			},
		}, "items")},
		{Name: "todo_read", Description: "读取当前任务清单", Parameters: obj(map[string]any{})},
		{Name: "update_steps", Description: "更新本轮执行的步骤清单（实时进度）。status: pending|in_progress|done|skipped|failed；带 key 时按 key 合并（推荐），replace=true 整份替换", Parameters: obj(map[string]any{
			"steps": map[string]any{
				"type": "array",
				"items": obj(map[string]any{
					"key":    str("稳定标识（同一件事前后用同一个 key，序号才不会跳）"),
					"title":  str("步骤描述"),
					"status": str("pending | in_progress | done | skipped | failed"),
					"note":   str("可选备注（失败原因/产出位置）"),
				}, "title"),
			},
			"replace": map[string]any{"type": "boolean", "description": "true=整份替换；默认按 key 合并"},
		}, "steps")},
		{Name: "step_read", Description: "读取当前步骤清单与进度（N/M）", Parameters: obj(map[string]any{})},
		{Name: "skill_list", Description: "列出可用的 skills（可从技能库加载专门的工作流）", Parameters: obj(map[string]any{})},
		{Name: "skill_view", Description: "读取某个 skill 的完整说明（SKILL.md）", Parameters: obj(map[string]any{
			"name": str("skill 名称"),
		}, "name")},
		{Name: "web_fetch", Description: "抓取网页并转为纯文本（只读）", Parameters: obj(map[string]any{
			"url":     str("http/https 地址"),
			"max_len": map[string]any{"type": "integer", "description": "最多字符数，默认 20000"},
		}, "url")},
		{Name: "web_search", Description: "用配置的搜索接口检索（未配置时明确返回不可用）", Parameters: obj(map[string]any{
			"query": str("搜索关键词"),
		}, "query")},
		{Name: "task_agent", Description: "派生子代理执行一个独立子任务（可并行多个），返回其结论", Parameters: obj(map[string]any{
			"prompt": str("交给子代理的任务描述（要自包含）"),
			"agent":  str("子代理类型：general | explore | review（默认 general）"),
		}, "prompt")},
		{Name: "apply_patch", Description: "按统一 diff 补丁修改文件（可一次改多个文件）", Parameters: obj(map[string]any{
			"patch": str("统一 diff 文本（--- / +++ / @@ 格式）"),
		}, "patch")},
		{Name: "run_workflow", Description: "并行/分阶段编排多个子代理：按 dependsOn 分波执行并汇总结果（对齐 agy run_workflow 的编排语义；这里用 JSON 步骤描述，不执行任意脚本代码）", Parameters: obj(map[string]any{
			"title": str("工作流名称（展示用）"),
			"steps": map[string]any{
				"type": "array",
				"items": obj(map[string]any{
					"id":        str("步骤 id（唯一）"),
					"prompt":    str("交给子代理的任务（要自包含）"),
					"agent":     str("子代理类型：general | explore | review"),
					"dependsOn": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "前置步骤 id"},
				}, "id", "prompt"),
			},
		}, "steps")},
	}
	if rt.mcp != nil {
		defs = append(defs, rt.mcp.ToolDefs()...)
	}
	return defs
}

// Execute 执行一次工具调用，返回给模型的结果文本。
func (rt *Runtime) Execute(ctx context.Context, call ToolCall) (string, error) {
	var args map[string]any
	if strings.TrimSpace(call.Args) == "" {
		args = map[string]any{}
	} else if err := json.Unmarshal([]byte(call.Args), &args); err != nil {
		return "", fmt.Errorf("参数不是合法 JSON：%w（收到：%s）", err, oneLine(call.Args, 200))
	}

	switch call.Name {
	case "read_file":
		return rt.ReadFile(strArg(args, "path"), intArg(args, "start", 0), intArg(args, "end", 0))

	case "write_file":
		path := strArg(args, "path")
		content := strArg(args, "content")
		appendMode := boolArg(args, "append", false)
		diff := ""
		if !appendMode {
			if old, err := rt.ReadFile(path, 0, 0); err == nil {
				diff = shortDiff(old, content)
			}
		}
		if err := rt.Guard(call.Name, args, ApprovalRequest{
			Title:  "写入文件 " + path,
			Detail: fmt.Sprintf("%d 字节%s", len(content), map[bool]string{true: "（追加）", false: ""}[appendMode]),
			Diff:   diff,
			Risk:   "medium",
		}); err != nil {
			return "", err
		}
		return rt.WriteFile(path, content, appendMode)

	case "edit_file":
		path := strArg(args, "path")
		oldT, newT := strArg(args, "old_string"), strArg(args, "new_string")
		if err := rt.Guard(call.Name, args, ApprovalRequest{
			Title:  "修改文件 " + path,
			Detail: "替换 " + oneLine(oldT, 80) + " → " + oneLine(newT, 80),
			Diff:   simpleDiff(oldT, newT),
			Risk:   "medium",
		}); err != nil {
			return "", err
		}
		return rt.EditFile(path, oldT, newT, boolArg(args, "replace_all", false))

	case "multi_edit":
		path := strArg(args, "path")
		rawEdits, _ := args["edits"].([]any)
		edits := make([]Edit, 0, len(rawEdits))
		for _, it := range rawEdits {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			edits = append(edits, Edit{
				Old:        strArg(m, "old_string"),
				New:        strArg(m, "new_string"),
				ReplaceAll: boolArg(m, "replace_all", false),
			})
		}
		if len(edits) == 0 {
			return "", fmt.Errorf("edits 不能为空")
		}
		if err := rt.Guard(call.Name, args, ApprovalRequest{
			Title:  fmt.Sprintf("批量修改 %s（%d 处）", path, len(edits)),
			Detail: "任一处失败则整体不写入",
			Risk:   "medium",
		}); err != nil {
			return "", err
		}
		return rt.MultiEdit(path, edits)

	case "list_dir":
		return rt.ListDir(strArg(args, "path"))
	case "glob":
		return rt.Glob(strArg(args, "path"), strArg(args, "pattern"))
	case "grep":
		return rt.Grep(strArg(args, "path"), strArg(args, "pattern"), strArg(args, "glob"),
			intArg(args, "context", 0), intArg(args, "limit", 200))

	case "run_command":
		command := strArg(args, "command")
		if strings.TrimSpace(command) == "" {
			return "", fmt.Errorf("command 不能为空")
		}
		if err := rt.Guard(call.Name, args, ApprovalRequest{
			Title:  "执行命令",
			Detail: command,
			Risk:   riskOf(command),
		}); err != nil {
			return "", err
		}
		rt.mu.Lock()
		rt.lastCommand = command
		rt.mu.Unlock()
		if boolArg(args, "run_in_background", false) {
			id := rt.bg.Start(rt.WorkDir, command, rt.shell(), rt.Emit)
			return fmt.Sprintf("已在后台启动，ID=%s。用 task_output 读输出、task_kill 终止。", id), nil
		}
		return rt.runForeground(ctx, command, intArg(args, "timeout", 60))

	case "task_list":
		return rt.bg.Render(), nil
	case "task_output":
		return rt.bg.Output(strArg(args, "id"), boolArg(args, "wait", true), intArg(args, "lines", 0))
	case "task_kill":
		return rt.bg.Kill(strArg(args, "id"))

	case "todo_write":
		raw, _ := args["items"].([]any)
		items := make([]Todo, 0, len(raw))
		for _, it := range raw {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			items = append(items, Todo{Text: strArg(m, "text"), Status: strArg(m, "status")})
		}
		rt.setTodos(items)
		return rt.renderTodos(), nil
	case "todo_read":
		return rt.renderTodos(), nil

	case "update_steps":
		raw, _ := args["steps"].([]any)
		steps := make([]Step, 0, len(raw))
		for _, it := range raw {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			steps = append(steps, Step{
				Key:    strArg(m, "key"),
				Title:  strArg(m, "title"),
				Status: strArg(m, "status"),
				Note:   strArg(m, "note"),
			})
		}
		if len(steps) == 0 {
			return "", fmt.Errorf("steps 不能为空（要清空请传 replace=true 与一个空数组，或调用 step_read 查看当前清单）")
		}
		rt.SetSteps(steps, boolArg(args, "replace", false))
		return rt.renderSteps(), nil
	case "step_read":
		return rt.renderSteps(), nil

	case "skill_list":
		return rt.skills.Render(), nil
	case "skill_view":
		return rt.skills.View(strArg(args, "name"))

	case "web_fetch":
		return rt.webFetch(strArg(args, "url"), intArg(args, "max_len", 20000))
	case "web_search":
		return rt.webSearch(ctx, strArg(args, "query"))

	case "task_agent":
		return rt.spawnSubagent(ctx, strArg(args, "prompt"), strArg(args, "agent"))

	case "run_workflow":
		return rt.runWorkflow(ctx, strArg(args, "title"), args["steps"])

	case "apply_patch":
		patch := strArg(args, "patch")
		if err := rt.Guard(call.Name, args, ApprovalRequest{
			Title:  "应用补丁",
			Detail: oneLine(patch, 200),
			Risk:   "medium",
		}); err != nil {
			return "", err
		}
		return rt.ApplyPatch(patch)
	}

	if rt.mcp != nil {
		if name, ok := rt.mcp.Owns(call.Name); ok {
			return rt.mcp.Call(ctx, name, call.Name, args)
		}
	}
	return "", fmt.Errorf("未知工具：%s", call.Name)
}

func riskOf(command string) string {
	if IsDestructive(command) {
		return "high"
	}
	if isReadOnlyCommand(command) {
		return "low"
	}
	return "medium"
}

func (rt *Runtime) shell() string {
	if rt.Settings.Shell != "" {
		return rt.Settings.Shell
	}
	if runtime.GOOS == "windows" {
		return "cmd"
	}
	if sh := envOr("SHELL", ""); sh != "" {
		return sh
	}
	return "/bin/sh"
}

func (rt *Runtime) runForeground(ctx context.Context, command string, timeoutS int) (string, error) {
	if timeoutS <= 0 || timeoutS > 600 {
		timeoutS = 60
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutS)*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		sh := rt.Settings.Shell
		if sh == "" || strings.EqualFold(sh, "cmd") {
			cmd = exec.CommandContext(cctx, "cmd", "/c", command)
		} else {
			cmd = exec.CommandContext(cctx, sh, "-c", command)
		}
	} else {
		cmd = exec.CommandContext(cctx, rt.shell(), "-c", command)
	}
	cmd.Dir = rt.WorkDir
	out, err := cmd.CombinedOutput()
	res := trimOutput(string(out), 16000)
	if cctx.Err() == context.DeadlineExceeded {
		return res + fmt.Sprintf("\n[超时] 命令超过 %d 秒已终止。长任务请用 run_in_background=true", timeoutS), nil
	}
	if err != nil {
		res += "\n[退出码非 0] " + err.Error()
	}
	if strings.TrimSpace(res) == "" {
		res = "（命令无输出，退出码 0）"
	}
	return res, nil
}

func trimOutput(s string, n int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if len(s) <= n {
		return s
	}
	head := s[:n*2/3]
	tail := s[len(s)-n/3:]
	return head + "\n…（中间省略 " + fmt.Sprint(len(s)-n) + " 字节）…\n" + tail
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(getenv(k)); v != "" {
		return v
	}
	return def
}

// ---------- 网页抓取与搜索 ----------

var tagRe = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>|<noscript[^>]*>.*?</noscript>`)
var blockRe = regexp.MustCompile(`(?i)</(p|div|br|li|tr|h[1-6]|section|article)>`)
var anyTagRe = regexp.MustCompile(`(?s)<[^>]+>`)
var spaceRe = regexp.MustCompile(`[ \t\x{00a0}]+`)
var blankRe = regexp.MustCompile(`\n{3,}`)

// htmlToText 把 HTML 粗略转成纯文本（足够模型阅读，不追求完美）。
func htmlToText(h string) string {
	h = tagRe.ReplaceAllString(h, " ")
	h = blockRe.ReplaceAllString(h, "\n")
	h = anyTagRe.ReplaceAllString(h, "")
	h = strings.ReplaceAll(h, "&nbsp;", " ")
	h = strings.ReplaceAll(h, "&amp;", "&")
	h = strings.ReplaceAll(h, "&lt;", "<")
	h = strings.ReplaceAll(h, "&gt;", ">")
	h = strings.ReplaceAll(h, "&quot;", `"`)
	h = strings.ReplaceAll(h, "&#39;", "'")
	h = spaceRe.ReplaceAllString(h, " ")
	h = blankRe.ReplaceAllString(h, "\n\n")
	return strings.TrimSpace(h)
}

func (rt *Runtime) webFetch(rawURL string, maxLen int) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("只支持 http/https 地址")
	}
	if maxLen <= 0 || maxLen > 200000 {
		maxLen = 20000
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "FusionAgent/2.5 (+https://github.com/fusionagent)")
	req.Header.Set("Accept", "text/html,application/json,text/plain;q=0.9,*/*;q=0.5")
	client := &http.Client{Timeout: 0, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, int64(maxLen)*4))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("HTTP %d：%s", resp.StatusCode, oneLine(string(body), 400)), nil
	}
	text := string(body)
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "html") || strings.Contains(text, "<html") {
		text = htmlToText(text)
	}
	if len(text) > maxLen {
		text = text[:maxLen] + "\n…（已截断）"
	}
	return fmt.Sprintf("%s\n\n%s", u.String(), text), nil
}

func (rt *Runtime) webSearch(ctx context.Context, query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", fmt.Errorf("query 不能为空")
	}
	tpl := strings.TrimSpace(rt.Settings.SearchURL)
	if tpl == "" {
		return "", fmt.Errorf("未配置搜索接口：web_search 需要 settings.searchUrl（例如自建 SearxNG 的 /search?q={query}&format=json）。" +
			"不影响其它功能；需要联网检索时请先配置")
	}
	u := strings.ReplaceAll(tpl, "{query}", url.QueryEscape(q))
	if !strings.Contains(tpl, "{query}") {
		sep := "?"
		if strings.Contains(tpl, "?") {
			sep = "&"
		}
		u = tpl + sep + "q=" + url.QueryEscape(q)
	}
	return rt.webFetch(u, 8000)
}

// ---------- 补丁 ----------

// ApplyPatch 应用统一 diff（仅支持 --- / +++ / @@ 的标准 hunk，不做 fuzz 匹配）。
func (rt *Runtime) ApplyPatch(patch string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	i := 0
	type filePatch struct {
		path  string
		hunks [][]string
	}
	var files []filePatch
	var cur *filePatch
	for i < len(lines) {
		line := lines[i]
		if strings.HasPrefix(line, "--- ") {
			path := ""
			if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "+++ ") {
				path = strings.TrimSpace(strings.TrimPrefix(lines[i+1], "+++ "))
				path = strings.TrimPrefix(path, "b/")
				i += 2
			} else {
				path = strings.TrimSpace(strings.TrimPrefix(line, "--- "))
				path = strings.TrimPrefix(path, "a/")
				i++
			}
			files = append(files, filePatch{path: path})
			cur = &files[len(files)-1]
			continue
		}
		if cur == nil {
			i++
			continue
		}
		if strings.HasPrefix(line, "@@") {
			hunk := []string{}
			i++
			for i < len(lines) {
				l := lines[i]
				if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "--- ") || l == "\\ No newline at end of file" {
					if l == "\\ No newline at end of file" {
						i++
						continue
					}
					break
				}
				hunk = append(hunk, l)
				i++
			}
			cur.hunks = append(cur.hunks, hunk)
			continue
		}
		i++
	}
	if len(files) == 0 {
		return "", fmt.Errorf("补丁格式无法解析（需要 --- / +++ / @@ 头）")
	}

	var report strings.Builder
	for _, f := range files {
		if strings.TrimSpace(f.path) == "" || f.path == "/dev/null" {
			continue
		}
		full, err := rt.ResolvePath(f.path)
		if err != nil {
			fmt.Fprintf(&report, "✗ %s：%v\n", f.path, err)
			continue
		}
		raw, readErr := readFileString(full)
		if readErr != nil {
			raw = ""
		}
		crlf := strings.Contains(raw, "\r\n")
		work := strings.ReplaceAll(raw, "\r\n", "\n")
		converted := strings.ReplaceAll(strings.Join(linesForFile(f.hunks), "\n"), "\r\n", "\n")
		_ = converted
		ok := true
		for hi, hunk := range f.hunks {
			var oldBlock, newBlock []string
			for _, l := range hunk {
				if l == "" {
					// 空行在 diff 中通常是上下文空行
					oldBlock = append(oldBlock, "")
					newBlock = append(newBlock, "")
					continue
				}
				switch l[0] {
				case ' ':
					oldBlock = append(oldBlock, l[1:])
					newBlock = append(newBlock, l[1:])
				case '-':
					oldBlock = append(oldBlock, l[1:])
				case '+':
					newBlock = append(newBlock, l[1:])
				}
			}
			oldText := strings.Join(oldBlock, "\n")
			newText := strings.Join(newBlock, "\n")
			if oldText == "" {
				work += newText
				continue
			}
			if !strings.Contains(work, oldText) {
				fmt.Fprintf(&report, "✗ %s：第 %d 个 hunk 找不到目标（请先 read_file 确认原文）\n", f.path, hi+1)
				ok = false
				break
			}
			work = strings.Replace(work, oldText, newText, 1)
		}
		if !ok {
			continue
		}
		if crlf {
			work = strings.ReplaceAll(work, "\n", "\r\n")
		}
		if err := writeFileString(full, work); err != nil {
			fmt.Fprintf(&report, "✗ %s：%v\n", f.path, err)
			continue
		}
		fmt.Fprintf(&report, "✓ %s 已更新（%d 个 hunk）\n", relTo(rt.WorkDir, full), len(f.hunks))
	}
	if strings.TrimSpace(report.String()) == "" {
		return "补丁未产生改动", nil
	}
	return report.String(), nil
}

func linesForFile(hunks [][]string) []string {
	var out []string
	for _, h := range hunks {
		out = append(out, h...)
	}
	return out
}

// ---------- 差异展示 ----------

// simpleDiff 生成一行提示式的差异（不做完整算法，够前端展示）。
func simpleDiff(oldT, newT string) string {
	ol := strings.Split(oldT, "\n")
	nl := strings.Split(newT, "\n")
	var sb strings.Builder
	for _, l := range ol {
		if l != "" {
			sb.WriteString("- " + l + "\n")
		}
	}
	for _, l := range nl {
		if l != "" {
			sb.WriteString("+ " + l + "\n")
		}
	}
	return trimOutput(sb.String(), 4000)
}

func shortDiff(oldRendered, newContent string) string {
	ol := strings.Split(oldRendered, "\n")
	prev := map[string]bool{}
	for _, l := range ol {
		prev[l] = true
	}
	var sb strings.Builder
	added := 0
	for _, l := range strings.Split(newContent, "\n") {
		if l == "" || prev["\t"+l] || prev[l] {
			continue
		}
		sb.WriteString("+ " + l + "\n")
		added++
		if added > 60 {
			sb.WriteString("…\n")
			break
		}
	}
	if added == 0 {
		return "（覆盖写入，内容与现有差异不大）"
	}
	return trimOutput(sb.String(), 4000)
}

func relTo(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}
