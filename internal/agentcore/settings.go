package agentcore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadSettings 按层合并设置文件，得到最终生效配置。
//
// 层序（后者覆盖前者，仅覆盖「显式出现」的字段）：
//
//	内置默认
//	~/.fusion/settings.json          用户级
//	<workdir>/.fusion/settings.json  项目级
//	--settings 指定的 JSON（内联或文件路径）
//	命令行/环境变量
//
// 合并策略：先读成 map 深合并，再一次性解码到 Settings，
// 避免「零值把上一层的有效值冲掉」这类经典问题。
func LoadSettings(workDir, extra string) (*Settings, []string, error) {
	layers := []string{}
	merged := map[string]any{}

	home := filepath.Join(Home(), "settings.json")
	if fileExists(home) {
		m, err := readJSONMap(home)
		if err != nil {
			return nil, layers, fmt.Errorf("读取 %s 失败：%w", home, err)
		}
		deepMerge(merged, m)
		layers = append(layers, home)
	}
	proj := filepath.Join(workDir, ".fusion", "settings.json")
	if fileExists(proj) {
		m, err := readJSONMap(proj)
		if err != nil {
			return nil, layers, fmt.Errorf("读取 %s 失败：%w", proj, err)
		}
		deepMerge(merged, m)
		layers = append(layers, proj)
	}
	if strings.TrimSpace(extra) != "" {
		m, err := parseSettingsArg(extra)
		if err != nil {
			return nil, layers, err
		}
		deepMerge(merged, m)
		layers = append(layers, "--settings")
	}

	s := DefaultSettings()
	if len(merged) > 0 {
		b, err := json.Marshal(merged)
		if err != nil {
			return nil, layers, err
		}
		if err := json.Unmarshal(b, s); err != nil {
			return nil, layers, fmt.Errorf("设置字段类型不匹配：%w", err)
		}
	}
	for i := range s.Providers {
		s.Providers[i].Normalize()
	}
	if s.Hooks == nil {
		s.Hooks = map[string][]Hook{}
	}
	if s.MCPServers == nil {
		s.MCPServers = map[string]MCPServer{}
	}
	return s, layers, nil
}

func parseSettingsArg(v string) (map[string]any, error) {
	trimmed := strings.TrimSpace(v)
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]any
		if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
			return nil, fmt.Errorf("--settings 不是合法 JSON：%w", err)
		}
		return m, nil
	}
	if fileExists(trimmed) {
		return readJSONMap(trimmed)
	}
	return nil, fmt.Errorf("--settings 既不是 JSON 也不是存在的文件：%s", trimmed)
}

func readJSONMap(p string) (map[string]any, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	// 容忍 UTF-8 BOM：Windows 编辑器常写入它，而 json.Unmarshal 会拒绝
	if err := json.Unmarshal(stripBOM(b), &m); err != nil {
		return nil, err
	}
	return m, nil
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if vm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, vm)
				continue
			}
			cp := map[string]any{}
			deepMerge(cp, vm)
			dst[k] = cp
			continue
		}
		dst[k] = v
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// SettingsFromPanel 由面板配置构造设置（面板是「模型来源」的唯一真相）。
//
// providers 来自面板网关；单个 agent 的 model 决定默认模型。
// 面板的 token 直接作为各提供方的 API Key（若提供方自身没配 Key）。
func SettingsFromPanel(providers []Provider, model string, workDir string) *Settings {
	s := DefaultSettings()
	s.Providers = providers
	s.Model = model
	if s.Model == "" && len(providers) > 0 && len(providers[0].Models) > 0 {
		s.Model = providers[0].Models[0]
	}
	return s
}

// LoadSettingsWithPanel 在 LoadSettings 基础上补一层「面板网关」来源。
//
// 语义：
//   - 本地写了 providers → 以本地为准（用户显式配置优先）
//   - 本地没有 providers，且 FUSION_PANEL 已注入 → 从面板拉取
//
// 这样在面板里点开的终端「开箱即用」，同时保留独立使用（手写 settings.json）的能力。
func LoadSettingsWithPanel(workDir, extra string) (*Settings, []string, error) {
	s, layers, err := LoadSettings(workDir, extra)
	if err != nil {
		return nil, layers, err
	}
	if len(s.Providers) == 0 && strings.TrimSpace(getenv("FUSION_PANEL")) != "" {
		if provs, def, err := FetchPanelProviders(); err == nil && len(provs) > 0 {
			s.Providers = provs
			if strings.TrimSpace(s.Model) == "" {
				s.Model = def
			}
			if s.Model == "" && len(provs[0].Models) > 0 {
				s.Model = provs[0].Models[0]
			}
			layers = append(layers, "面板网关")
		} else if err != nil {
			// 不要静默失败：否则用户只看到「未配置任何提供方」，以为是面板没配。
			// 常见原因是缺少 FUSION_TOKEN（在面板终端里会自动注入，手工运行时需要自己给）。
			s.PanelError = err.Error()
			layers = append(layers, "面板网关（拉取失败）")
		}
	}
	return s, layers, nil
}

// SaveUserSettings 把设置写入用户级文件（供面板「Agent 设置」页使用）。
func SaveUserSettings(s *Settings) error {
	dir := Home()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "settings.json"), b, 0o600)
}

// EnsureDefaultSettings 首次运行时写一份带注释意图的模板，降低配置门槛。
func EnsureDefaultSettings() (string, bool, error) {
	p := filepath.Join(Home(), "settings.json")
	if fileExists(p) {
		return p, false, nil
	}
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return p, false, err
	}
	sample := map[string]any{
		"model": "deepseek-v4-flash",
		"providers": []map[string]any{
			{
				"id":       "local",
				"name":     "面板网关",
				"protocol": "openai",
				"baseUrl":  "http://127.0.0.1:8890/v1",
				"apiKey":   "fusion-local",
				"models":   []string{"deepseek-v4-flash"},
			},
		},
		"mode":              "default",
		"sandbox":           true,
		"autoCompact":       true,
		"effort":            "medium",
		"maxTurns":          100,
		"includeHiddenDirs": false,
	}
	b, _ := json.MarshalIndent(sample, "", "  ")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return p, false, err
	}
	return p, true, nil
}
