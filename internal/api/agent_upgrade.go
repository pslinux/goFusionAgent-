package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fusionagent/internal/db"
)

// UpgradeResult 是一次升级的执行结果。
type UpgradeResult struct {
	OK        bool   `json:"ok"`
	AgentID   string `json:"agentId"`
	Command   string `json:"command"`
	Before    string `json:"before"`
	After     string `json:"after"`
	Log       string `json:"log"`
	DurationS int    `json:"durationS"`
	Changed   bool   `json:"changed"`
	Error     string `json:"error,omitempty"`
	// Warning 是「命令成功但结果不符合预期」的提示（例如新版已装、PATH 仍指向旧版）。
	// 与 Error 分开：升级过程本身没失败，但用户需要知道为什么版本号没变。
	Warning string `json:"warning,omitempty"`
}

// newestMiseInstalledVersion 找出某命令在 mise installs 目录下的最新版本。
// 用于判断「新版本其实已装好，只是 PATH 没切过去」。
func newestMiseInstalledVersion(cmd string) string {
	cmd = firstToken(cmd)
	if cmd == "" {
		return ""
	}
	root := miseInstallsDir()
	if root == "" {
		return ""
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// 目录名形如 npm-openclaw、claude、npm-moonshot-ai-kimi-code
		if !strings.HasSuffix(e.Name(), "-"+cmd) && e.Name() != cmd {
			continue
		}
		// 该工具下可能有多个版本目录，取「版本号」最大者
		vers, err := os.ReadDir(filepath.Join(root, e.Name()))
		if err != nil {
			continue
		}
		for _, v := range vers {
			if v.IsDir() && looksLikeVersion(v.Name()) {
				if best == "" || versionLess(best, v.Name()) {
					best = v.Name()
				}
			}
		}
	}
	return best
}

// miseInstallsDir 返回 mise installs 目录（可用 MISE_DATA_DIR 覆盖）。
func miseInstallsDir() string {
	if d := os.Getenv("MISE_DATA_DIR"); d != "" {
		return filepath.Join(d, "installs")
	}
	// 常见布局：<Toolchain>/mise/installs，可通过 PATH 里的 mise 目录反推
	for _, p := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		p = strings.ReplaceAll(p, "/", string(os.PathSeparator))
		if i := strings.Index(p, "mise"+string(os.PathSeparator)+"installs"); i > 0 {
			return p[:i] + "mise" + string(os.PathSeparator) + "installs"
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "mise", "installs")
}

// miseShimDir 返回 mise shims 目录，用于提示用户调整 PATH 顺序。
func miseShimDir() string {
	if d := os.Getenv("MISE_DATA_DIR"); d != "" {
		return filepath.Join(d, "shims")
	}
	for _, p := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		p = strings.ReplaceAll(p, "/", string(os.PathSeparator))
		if strings.HasSuffix(p, "mise"+string(os.PathSeparator)+"shims") {
			return p
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "mise/shims"
	}
	return filepath.Join(home, ".local", "share", "mise", "shims")
}

// handleAgentUpgrade 执行一键升级：跑升级命令 → 复测版本 → 写审计与版本记录。
// POST /api/agents/:id/upgrade
func (s *Server) handleAgentUpgrade(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}
	a, ok := s.agents.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]interface{}{"error": "agent 不存在"})
		return
	}
	if a.Command == "__self__" {
		writeJSON(w, 400, map[string]interface{}{
			"error": "内置 Fusion Agent 随面板升级，请更新面板本体（发布包或 git pull 后重新构建）",
		})
		return
	}

	before := s.probeAgentVersion(agentRef{ID: a.ID, Name: a.Name, Command: a.Command})
	if !before.Installed {
		writeJSON(w, 400, map[string]interface{}{
			"error":  "该 Agent 尚未安装，无法升级。请先安装后再试。",
			"detail": before,
		})
		return
	}
	if !before.CanUpgrade || before.UpgradeCmd == "" {
		writeJSON(w, 400, map[string]interface{}{
			"error":  "未识别到可用的升级方式：" + before.Note,
			"detail": before,
		})
		return
	}

	start := time.Now()
	out, err := runShell(before.UpgradeCmd, 10*time.Minute)
	after := s.probeAgentVersion(agentRef{ID: a.ID, Name: a.Name, Command: a.Command})

	res := UpgradeResult{
		OK:        err == nil,
		AgentID:   id,
		Command:   before.UpgradeCmd,
		Before:    before.Version,
		After:     after.Version,
		Log:       formatUpgradeLog(out),
		DurationS: int(time.Since(start).Seconds()),
		Changed:   before.Version != "" && after.Version != "" && before.Version != after.Version,
	}
	if err != nil {
		res.Error = err.Error()
		res.OK = false
	}

	// 升级命令跑完了，但复测版本没变 —— 这在 mise 管理的工具上很常见：
	// `mise upgrade` / `mise use` 只换了 mise 侧记录，而 PATH 里往往还残留着
	// **固定版本目录**（如 .../installs/npm-openclaw/2026.9.6/node_modules/.bin），
	// 它排在 mise/shims 前面，于是命令仍解析到旧版本。
	// 这时如果只报「升级成功、版本未变」，用户会以为按钮坏了（真实踩过）。
	// 因此这里主动检测并给出可执行的修复指引，而不是静默成功。
	if res.OK && !res.Changed && after.Manager == "mise" {
		if newest := newestMiseInstalledVersion(a.Command); newest != "" && newest != after.Version {
			res.Warning = "已安装新版本 " + newest + "，但命令仍解析到旧版本 " + after.Version +
				"。原因：PATH 里固定版本目录优先于 mise shims。" +
				"处理：把 " + miseShimDir() + " 移到 PATH 靠前位置（或重启终端后再试）。"
		}
	}

	result := "ok"
	if !res.OK {
		result = "fail"
	}
	s.auditReq(r, "agent.upgrade", id, map[string]interface{}{
		"cmd": res.Command, "before": res.Before, "after": res.After, "changed": res.Changed, "err": res.Error,
	}, result, time.Since(start))

	if s.db != nil {
		up := ""
		if res.OK {
			up = time.Now().UTC().Format(time.RFC3339)
		}
		_ = s.db.SaveAgentVersion(db.AgentVersion{
			AgentID: id, Version: after.Version, Manager: after.Manager,
			CheckedAt: after.CheckedAt, UpgradedAt: up, Note: after.Note,
		})
	}

	writeJSON(w, 200, res)
}

// runShell 用系统 shell 执行一条命令（升级命令通常带 < > | 等），返回合并输出。
func runShell(line string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/c", line)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", line)
	}
	// 升级命令需要能访问包源，因此不能清空环境；只去掉会干扰的网关变量
	cmd.Env = baseEnv()
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out) + "\n[超时] 升级命令执行超过 " + timeout.String() + " 已终止", fmt.Errorf("升级超时")
	}
	return string(out), err
}

// osEnviron 包装 os.Environ，便于测试替换。
var osEnviron = os.Environ
