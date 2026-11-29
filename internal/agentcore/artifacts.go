package agentcore

import (
	"encoding/json"
	"os"
	"strings"
)

// ArtifactPaths 返回一次工具调用「实际落盘的文件」（绝对路径）。
//
// 为什么放在 agentcore 而不是 api 层：
//   - 哪些工具会写文件，是这一层的事实（write_file / edit_file / multi_edit / apply_patch）；
//   - 路径必须经过 ResolvePath 才可信（相对路径按工作目录解析、越界拒绝），
//     api 层去猜会和工具的真实行为分叉。
//
// 只在工具**成功之后**由调用方使用（失败时文件没变；把失败也记进
// 「Agent 生成」清单会让用户点开一个还是旧内容的文件）。
//
// 返回空切片表示「这次调用没有产生文件」或「路径无法解析」。
func (rt *Runtime) ArtifactPaths(call ToolCall) []string {
	args := map[string]any{}
	if strings.TrimSpace(call.Args) != "" {
		if err := json.Unmarshal([]byte(call.Args), &args); err != nil {
			return nil
		}
	}
	switch call.Name {
	case "write_file", "edit_file", "multi_edit":
		p, _ := args["path"].(string)
		return rt.existingFile(p)
	case "apply_patch":
		patch, _ := args["patch"].(string)
		return rt.patchTargets(patch)
	}
	return nil
}

// patchTargets 从统一 diff 里取出 +++ 侧的目标文件。
//
// 只取 +++ 是因为它就是「写入后的文件」：--- 侧可能是 /dev/null（新建文件），
// 也可能是旧路径（重命名）。取错会让清单指向一个不存在的文件。
func (rt *Runtime) patchTargets(patch string) []string {
	if strings.TrimSpace(patch) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "+++ ") {
			continue
		}
		p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
		p = strings.TrimPrefix(p, "b/")
		// diff 头部可能带制表符后的时间戳，取第一个字段
		if i := strings.IndexAny(p, "\t"); i >= 0 {
			p = p[:i]
		}
		for _, full := range rt.existingFile(p) {
			if !seen[full] {
				seen[full] = true
				out = append(out, full)
			}
		}
	}
	return out
}

// existingFile 解析路径并要求它当前确实是一个普通文件。
//
// 要求「存在」不是多余：apply_patch 里被删除的文件（+++ /dev/null）不该进清单。
func (rt *Runtime) existingFile(p string) []string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/dev/null" {
		return nil
	}
	full, err := rt.ResolvePath(p)
	if err != nil {
		return nil
	}
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		return nil
	}
	return []string{full}
}
