package agentcore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Plugin 是一个本地插件包：一个目录 + plugin.json 清单。
//
// 为什么不用 agy 的「市场 + 远程下载」模型：本产品要保持零外部依赖、
// 离线可用，且不引入任何需要登录的账号体系。因此插件的生命周期完全落在
// 本地文件系统上：
//
//	~/.fusion/plugins/<name>/plugin.json   <- 清单
//	~/.fusion/plugins/<name>/skills/...    <- 技能（按 SKILL.md 目录组织）
//	~/.fusion/plugins.json                 <- 启用状态注册表
//
// 这样 `plugin install ./x` 就是把目录拷进来，`plugin enable/disable` 只改
// 一行 JSON，无需网络、无需市场账号。
type Plugin struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Author      string `json:"author,omitempty"`
	// Skills 是相对插件目录的技能子目录（默认 "skills"）
	Skills string `json:"skills,omitempty"`
	// MCPServers 插件自带的 MCP 服务（可选）
	MCPServers map[string]MCPServer `json:"mcpServers,omitempty"`

	// Dir 是插件在磁盘上的目录（不写入清单）
	Dir string `json:"-"`
	// Enabled 来自注册表（不写入清单）
	Enabled bool `json:"-"`
	// RegistryOnly 表示注册表里有记录但目录已丢失
	RegistryOnly bool `json:"-"`
}

// pluginRegistry 是 ~/.fusion/plugins.json 的结构。
type pluginRegistry struct {
	Plugins map[string]pluginEntry `json:"plugins"`
}

type pluginEntry struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
}

func pluginsDir() string { return filepath.Join(Home(), "plugins") }

func registryPath() string { return filepath.Join(Home(), "plugins.json") }

func loadRegistry() (*pluginRegistry, error) {
	reg := &pluginRegistry{Plugins: map[string]pluginEntry{}}
	b, err := os.ReadFile(registryPath())
	if err != nil {
		if os.IsNotExist(err) {
			return reg, nil
		}
		return nil, err
	}
	if len(b) == 0 {
		return reg, nil
	}
	if err := json.Unmarshal(stripBOM(b), reg); err != nil {
		// 注册表损坏时不要静默清空：用户的启用状态不该被我们悄悄丢掉。
		return nil, fmt.Errorf("插件注册表损坏（%s）：%w", registryPath(), err)
	}
	if reg.Plugins == nil {
		reg.Plugins = map[string]pluginEntry{}
	}
	return reg, nil
}

func saveRegistry(reg *pluginRegistry) error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(registryPath(), b, 0o600)
}

// ListPlugins 汇总「磁盘上的插件」与「注册表记录」，合并成一个视图。
//
// 两条来源都要看：光看目录会漏掉「目录被删但注册表还在」的残留；
// 光看注册表则无法发现手工拷进来的插件。
func ListPlugins() ([]Plugin, error) {
	reg, err := loadRegistry()
	if err != nil {
		return nil, err
	}
	byName := map[string]Plugin{}
	entries, _ := os.ReadDir(pluginsDir())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(pluginsDir(), e.Name())
		p, err := readPluginManifest(dir)
		if err != nil {
			// 清单缺失/损坏不应让整个列表失败，用目录名占位并标注
			byName[e.Name()] = Plugin{Name: e.Name(), Dir: dir, Description: "（清单无效：" + err.Error() + "）"}
			continue
		}
		byName[p.Name] = p
	}
	for name, ent := range reg.Plugins {
		if p, ok := byName[name]; ok {
			p.Enabled = ent.Enabled
			byName[name] = p
			continue
		}
		// 注册表有、磁盘无
		byName[name] = Plugin{
			Name: name, Version: ent.Version, Enabled: ent.Enabled,
			Dir: ent.Path, RegistryOnly: true,
		}
	}
	out := make([]Plugin, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// readPluginManifest 读取 <dir>/plugin.json。
func readPluginManifest(dir string) (Plugin, error) {
	b, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return Plugin{}, err
	}
	var p Plugin
	if err := json.Unmarshal(stripBOM(b), &p); err != nil {
		return Plugin{}, fmt.Errorf("plugin.json 解析失败：%w", err)
	}
	if strings.TrimSpace(p.Name) == "" {
		// 清单没写 name 时用目录名：否则会出现「名字为空」的幽灵条目
		p.Name = filepath.Base(dir)
	}
	if p.Skills == "" {
		p.Skills = "skills"
	}
	p.Dir = dir
	return p, nil
}

// FindPlugin 按名字查找（先查已安装目录，再查注册表）。
func FindPlugin(name string) (Plugin, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Plugin{}, fmt.Errorf("插件名不能为空")
	}
	all, err := ListPlugins()
	if err != nil {
		return Plugin{}, err
	}
	for _, p := range all {
		if strings.EqualFold(p.Name, name) {
			return p, nil
		}
	}
	return Plugin{}, fmt.Errorf("未安装插件：%s", name)
}

// ValidatePlugin 检查清单与技能文件是否自洽。
//
// strict=true 时把「没有 skills 也没有 mcpServers」也当作问题：
// 一个什么都不提供的插件，装进来只会占位。
func ValidatePlugin(dir string, strict bool) (problems []string, err error) {
	p, err := readPluginManifest(dir)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Version) == "" {
		problems = append(problems, "plugin.json 缺少 version")
	}
	skillsRoot := filepath.Join(dir, p.Skills)
	skillDirs, _ := os.ReadDir(skillsRoot)
	skillCount := 0
	for _, e := range skillDirs {
		if !e.IsDir() {
			continue
		}
		md := filepath.Join(skillsRoot, e.Name(), "SKILL.md")
		if _, statErr := os.Stat(md); statErr != nil {
			problems = append(problems, "技能目录缺少 SKILL.md："+e.Name())
			continue
		}
		skillCount++
	}
	if skillCount == 0 && len(p.MCPServers) == 0 {
		msg := "插件既没有技能也没有 MCP 服务（不会产生任何效果）"
		if strict {
			problems = append(problems, msg)
		}
	}
	for n, s := range p.MCPServers {
		if strings.TrimSpace(s.Command) == "" {
			problems = append(problems, "MCP 服务 "+n+" 缺少 command")
		}
	}
	return problems, nil
}

// InstallPlugin 从本地目录安装（拷贝到 ~/.fusion/plugins/<name>）。
//
// 先校验再落盘：装一半失败的插件比装不进来更糟——用户会以为装好了。
func InstallPlugin(srcDir string) (Plugin, error) {
	srcDir = strings.TrimSpace(srcDir)
	if srcDir == "" {
		return Plugin{}, fmt.Errorf("用法：plugin install <本地目录>")
	}
	abs, err := filepath.Abs(srcDir)
	if err != nil {
		return Plugin{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return Plugin{}, fmt.Errorf("找不到插件目录：%s", abs)
	}
	if !st.IsDir() {
		return Plugin{}, fmt.Errorf("不是目录：%s", abs)
	}
	p, err := readPluginManifest(abs)
	if err != nil {
		return Plugin{}, err
	}
	if problems, err := ValidatePlugin(abs, false); err != nil {
		return Plugin{}, err
	} else if len(problems) > 0 {
		return Plugin{}, fmt.Errorf("插件校验未通过：%s", strings.Join(problems, "；"))
	}

	dst := filepath.Join(pluginsDir(), sanitizePluginName(p.Name))
	if _, err := os.Stat(dst); err == nil {
		return Plugin{}, fmt.Errorf("插件 %s 已安装（先 plugin uninstall %s 再装）", p.Name, p.Name)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return Plugin{}, err
	}
	// 先拷到临时目录再改名：中途失败不会留下半个插件
	tmp := dst + ".installing"
	_ = os.RemoveAll(tmp)
	if err := copyTree(abs, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return Plugin{}, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(tmp)
		return Plugin{}, err
	}

	reg, err := loadRegistry()
	if err != nil {
		return Plugin{}, err
	}
	reg.Plugins[p.Name] = pluginEntry{Enabled: true, Path: dst, Version: p.Version}
	if err := saveRegistry(reg); err != nil {
		return Plugin{}, err
	}
	p.Dir = dst
	p.Enabled = true
	return p, nil
}

// UninstallPlugin 删除插件目录与注册表记录。
func UninstallPlugin(name string) error {
	p, err := FindPlugin(name)
	if err != nil {
		return err
	}
	if p.Dir != "" {
		if err := os.RemoveAll(p.Dir); err != nil {
			return err
		}
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	delete(reg.Plugins, p.Name)
	return saveRegistry(reg)
}

// SetPluginEnabled 开启/关闭插件（只改注册表）。
func SetPluginEnabled(name string, enabled bool) (Plugin, error) {
	p, err := FindPlugin(name)
	if err != nil {
		return Plugin{}, err
	}
	if p.RegistryOnly {
		return Plugin{}, fmt.Errorf("插件 %s 的目录已丢失（%s），请重新安装", p.Name, p.Dir)
	}
	reg, err := loadRegistry()
	if err != nil {
		return Plugin{}, err
	}
	reg.Plugins[p.Name] = pluginEntry{Enabled: enabled, Path: p.Dir, Version: p.Version}
	if err := saveRegistry(reg); err != nil {
		return Plugin{}, err
	}
	p.Enabled = enabled
	return p, nil
}

// ImportPlugins 从其它工具（Agent / IDE）的技能目录导入技能为插件。
//
// 支持的来源（大小写不敏感；`all` = 全部已知来源）：
//
//	claude     ~/.claude/skills
//	gemini     ~/.gemini/skills
//	codex      ~/.codex/skills
//	copilot    ~/.copilot/skills（VS Code Copilot 的扁平技能目录）
//	vscode     ~/.vscode/agent-plugins（VS Code 同步下来的定制插件，含 .plugin/plugin.json）
//	codebuddy  ~/.codebuddy/plugins（读 installed_plugins.json 的 installPath，逐个找 SKILL.md）
//	dir:<路径> 任意目录（递归查找 SKILL.md，便于「我自己的技能库」）
//
// 三条实际踩到的目录差异（这也是为什么不能只写「根目录下每个子目录 + SKILL.md」）：
//  1. VS Code 的技能是**扁平**的：`~/.copilot/skills/<name>/SKILL.md`，与 claude 一致；
//  2. VS Code 的同步插件是 `.../agent-plugins/<host>/<id>/.plugin/plugin.json` +
//     平行的 `skills/` 目录，层级不固定，必须递归；
//  3. CodeBuddy 的插件在 `plugins/cache/<marketplace>/<plugin>/<version>/`，
//     由 `installed_plugins.json` 记录 installPath（版本目录名可能是 `unknown`），
//     直接扫目录会漏，必须按清单走。
func ImportPlugins(source string) (imported []string, skipped []string, err error) {
	return ImportPluginsSelected(source, nil)
}

// ImportableSkill 是一个「可导入但尚未导入」的技能（供面板勾选）。
type ImportableSkill struct {
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	Description string `json:"description,omitempty"`
	Exists      bool   `json:"exists"` // 同名插件已存在 → 面板置灰
}

// ListImportableSkills 列出来源下所有可导入技能（不写盘，纯只读）。
//
// 为什么必须提供这一步：实测 `~/.vscode/agent-plugins` 下有 600+
// 个 SKILL.md（awesome-copilot 市场快照）。「一键全导入」会把几百个
// 技能塞进插件目录，列表爆炸且几乎都不是用户想要的。
func ListImportableSkills(source string) ([]ImportableSkill, error) {
	roots, err := skillImportRoots(source)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []ImportableSkill{}
	for _, root := range roots {
		for _, hit := range scanSkillDirs(root) {
			key := strings.ToLower(hit.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			_, exists := FindPlugin(hit.Name)
			desc := ""
			if name, d := skillFrontMatter(filepath.Join(hit.Dir, "SKILL.md")); name != "" {
				desc = d
			}
			out = append(out, ImportableSkill{
				Name: hit.Name, Dir: hit.Dir, Description: desc, Exists: exists == nil,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ImportPluginsSelected 按名字筛选导入；names 为空表示「全部」（保留 CLI 语义）。
func ImportPluginsSelected(source string, names []string) (imported []string, skipped []string, err error) {
	roots, err := skillImportRoots(source)
	if err != nil {
		return nil, nil, err
	}
	if len(roots) == 0 {
		return nil, nil, fmt.Errorf("没有找到可导入的技能目录（来源：%s）", source)
	}
	want := map[string]bool{}
	for _, n := range names {
		if k := strings.ToLower(strings.TrimSpace(n)); k != "" {
			want[k] = true
		}
	}
	selective := len(want) > 0

	found := map[string]skillHit{} // 归一化 name → 源目录
	order := []string{}
	for _, root := range roots {
		for _, hit := range scanSkillDirs(root) {
			key := strings.ToLower(hit.Name)
			if _, dup := found[key]; dup {
				continue
			}
			if selective && !want[key] {
				continue
			}
			found[key] = hit
			order = append(order, hit.Name)
		}
	}
	if len(order) == 0 {
		if selective {
			return nil, nil, fmt.Errorf("这些名字在来源「%s」里没有找到（可能是上层目录不是技能库）", source)
		}
		return nil, nil, fmt.Errorf("这些目录里没有找到 SKILL.md：%s", strings.Join(roots, "、"))
	}
	sort.Strings(order)
	for _, name := range order {
		hit := found[strings.ToLower(name)]
		if _, findErr := FindPlugin(name); findErr == nil {
			skipped = append(skipped, name)
			continue
		}
		if err := importSkillAsPlugin(hit.Dir, name); err != nil {
			skipped = append(skipped, name+"（"+err.Error()+"）")
			continue
		}
		imported = append(imported, name)
	}
	sort.Strings(imported)
	sort.Strings(skipped)
	return imported, skipped, nil
}

// SkillImportSource 描述一个可导入的来源（供面板列出「能导什么」）。
type SkillImportSource struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Dirs     []string `json:"dirs"`
	Exists   bool     `json:"exists"`
	SkillNum int      `json:"skillNum"`
	Note     string   `json:"note,omitempty"`
}

// SkillImportSources 列出所有已知来源及其可用性（面板「技能导入」用）。
// 只有 exists=true 的来源才值得显示为可点，其余显示为「未检测到」。
func SkillImportSources() []SkillImportSource {
	ids := []struct{ id, name, note string }{
		{"claude", "Claude Code", "~/.claude/skills"},
		{"gemini", "Gemini CLI", "~/.gemini/skills"},
		{"codex", "Codex", "~/.codex/skills"},
		{"copilot", "VS Code Copilot", "~/.copilot/skills（扁平结构）"},
		{"vscode", "VS Code 同步插件", "~/.vscode/agent-plugins（递归找 SKILL.md）"},
		{"codebuddy", "CodeBuddy 插件", "~/.codebuddy/plugins（按 installed_plugins.json）"},
	}
	out := make([]SkillImportSource, 0, len(ids))
	for _, it := range ids {
		roots, _ := skillImportRoots(it.id)
		src := SkillImportSource{ID: it.id, Name: it.name, Dirs: roots, Note: it.note}
		for _, r := range roots {
			if st, err := os.Stat(r); err == nil && st.IsDir() {
				src.Exists = true
				src.SkillNum += len(scanSkillDirs(r))
			}
		}
		out = append(out, src)
	}
	return out
}

// skillImportRoots 把一个来源展开为要扫描的根目录列表。
func skillImportRoots(source string) ([]string, error) {
	home, _ := os.UserHomeDir()
	src := strings.ToLower(strings.TrimSpace(source))
	// dir:<路径>：用户指定的任意目录
	if strings.HasPrefix(src, "dir:") {
		p := strings.TrimSpace(strings.TrimPrefix(src, "dir:"))
		if p == "" {
			return nil, fmt.Errorf("用法：dir:<绝对路径>")
		}
		return []string{p}, nil
	}
	switch src {
	case "", "all":
		out := []string{
			filepath.Join(home, ".claude", "skills"),
			filepath.Join(home, ".gemini", "skills"),
			filepath.Join(home, ".codex", "skills"),
			filepath.Join(home, ".copilot", "skills"),
			filepath.Join(home, ".vscode", "agent-plugins"),
		}
		return append(out, codeBuddyPluginDirs(home)...), nil
	case "claude":
		return []string{filepath.Join(home, ".claude", "skills")}, nil
	case "gemini":
		return []string{filepath.Join(home, ".gemini", "skills")}, nil
	case "codex":
		return []string{filepath.Join(home, ".codex", "skills")}, nil
	case "copilot", "vscode-copilot":
		return []string{
			filepath.Join(home, ".copilot", "skills"),
			filepath.Join(home, "AppData", "Roaming", "Code", "User", "prompts"),
		}, nil
	case "vscode", "vscode-plugins":
		// 只扫「同步下来的定制插件」目录：`~/.vscode/extensions` 里是
		// 几百个扩展（含各自的 node_modules），扫它只会导入一堆无关文件，
		// 还会让「检测来源」这一步卡到秒级。
		return []string{
			filepath.Join(home, ".vscode", "agent-plugins"),
		}, nil
	case "codebuddy", "code-buddy":
		dirs := codeBuddyPluginDirs(home)
		if len(dirs) == 0 {
			return []string{filepath.Join(home, ".codebuddy", "plugins")}, nil
		}
		return dirs, nil
	}
	return nil, fmt.Errorf("不支持的来源：%s（可选 claude / gemini / codex / copilot / vscode / codebuddy / dir:<路径> / all）", source)
}

// codeBuddyPluginDirs 从 installed_plugins.json 读出各插件的 installPath。
//
// 为什么不直接扫 plugins/cache：目录名带版本（甚至 `unknown`），
// 且 marketplace 层数会变；清单是唯一稳定的入口。
func codeBuddyPluginDirs(home string) []string {
	manifest := filepath.Join(home, ".codebuddy", "plugins", "installed_plugins.json")
	b, err := os.ReadFile(manifest)
	if err != nil {
		return nil
	}
	var payload struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(stripBOM(b), &payload) != nil {
		return nil
	}
	out := []string{}
	for _, list := range payload.Plugins {
		for _, it := range list {
			p := strings.TrimSpace(it.InstallPath)
			if p == "" {
				continue
			}
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// skillHit 是扫描到的一个技能目录。
type skillHit struct {
	Name string
	Dir  string
}

// isDirFollow 判断是否为目录，**跟随符号链接**。
//
// 为什么必须跟随：VS Code / CodeBuddy 的技能常以 junction / symlink 安装
// （社区插件管理器的常见做法），不跟随就一个都扫不到——
// 实测 `~/.codebuddy/plugins/cache` 下的目录全是链接。
func isDirFollow(e os.DirEntry, parent string) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	st, err := os.Stat(filepath.Join(parent, e.Name()))
	return err == nil && st.IsDir()
}

// maxSkillScanFiles 是「一个来源最多扫多少个 SKILL.md」的硬上限。
//
// 为什么需要：`~/.vscode/extensions` 有数百个目录，逐个 stat SKILL.md
// 会把「检测来源」这一步拖到秒级；面板一打开就卡住是不可接受的。
// 超过上限就停：用户真正的技能库不会有上千个。
const maxSkillScanFiles = 400

// scanSkillDirs 在一个根目录下递归查找 SKILL.md（深度上限 6，避免扫爆 node_modules）。
//
// 返回的 Name 优先取 front matter 的 name，其次目录名——与 LoadSkills 的规则一致，
// 否则「导入后名字变了」会让用户找不到自己刚导的技能。
func scanSkillDirs(root string) []skillHit {
	out := []skillHit{}
	seen := map[string]bool{}
	files := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 6 || files >= maxSkillScanFiles {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		// 当前目录本身就是一个技能
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(e.Name(), "SKILL.md") {
				continue
			}
			files++
			md := filepath.Join(dir, e.Name())
			name, _ := skillFrontMatter(md)
			if name == "" {
				name = filepath.Base(dir)
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, skillHit{Name: name, Dir: dir})
		}
		for _, e := range entries {
			if !isDirFollow(e, dir) {
				continue
			}
			// 跳过明显无关的重目录：它们是「依赖」而不是技能
			switch strings.ToLower(e.Name()) {
			case "node_modules", ".git", "dist", "build", "__pycache__", ".venv", "venv":
				continue
			}
			walk(filepath.Join(dir, e.Name()), depth+1)
		}
	}
	walk(root, 0)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// importSkillAsPlugin 把一个 SKILL.md 目录包装成插件。
func importSkillAsPlugin(srcDir, name string) error {
	dst := filepath.Join(pluginsDir(), sanitizePluginName(name))
	skillDst := filepath.Join(dst, "skills", sanitizePluginName(name))
	if err := os.MkdirAll(skillDst, 0o700); err != nil {
		return err
	}
	if err := copyTree(srcDir, skillDst); err != nil {
		return err
	}
	manifest := map[string]any{
		"name": name, "version": "0.0.0-imported",
		"description": "从其它 Agent 导入的技能",
		"skills":      "skills",
	}
	b, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(dst, "plugin.json"), b, 0o600); err != nil {
		return err
	}
	reg, err := loadRegistry()
	if err != nil {
		return err
	}
	reg.Plugins[name] = pluginEntry{Enabled: true, Path: dst, Version: "0.0.0-imported"}
	return saveRegistry(reg)
}

// PluginSkillRoots 返回「已启用插件」的技能根目录（供 LoadSkills 合并）。
//
// 字段用小写匿名结构体，是为了能直接与 LoadSkills 内部的 roots 同类型 append
// （Go 的匿名结构体类型按字段名逐字比较，Dir/Source 与 dir/source 并不兼容）。
func PluginSkillRoots() []struct{ dir, source string } {
	out := []struct{ dir, source string }{}
	plugins, err := ListPlugins()
	if err != nil {
		return out
	}
	for _, p := range plugins {
		if !p.Enabled || p.RegistryOnly || p.Dir == "" {
			continue
		}
		skills := p.Skills
		if skills == "" {
			skills = "skills"
		}
		out = append(out, struct{ dir, source string }{
			dir:    filepath.Join(p.Dir, skills),
			source: "plugin:" + p.Name,
		})
	}
	return out
}

// stripBOM 去掉 UTF-8 BOM。
//
// Windows 上这是高频问题：PowerShell 5.1 的 `Set-Content -Encoding utf8`、
// 记事本「UTF-8」另存都会写入 EF BB BF，而 json.Unmarshal 会直接报
// `invalid character '\ufeff'`。用户手写一份 plugin.json/settings.json
// 就装不上，却很难看出是看不见的字节在作怪——所以在这里统一容错。
func stripBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

// sanitizePluginName 把插件名收敛成安全的目录名，避免 "../" 之类的越界。
func sanitizePluginName(name string) string {
	name = strings.TrimSpace(name)
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			sb.WriteRune(r)
		default:
			sb.WriteRune('-')
		}
	}
	out := strings.Trim(sb.String(), ".-")
	if out == "" {
		out = "plugin"
	}
	return out
}

// copyTree 递归拷贝目录（跳过 .git，避免把仓库历史一起搬走）。
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o700)
		}
		if info.IsDir() && info.Name() == ".git" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}
