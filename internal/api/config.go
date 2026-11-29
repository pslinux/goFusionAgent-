package api

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"fusionagent/internal/config"
)

// handleConfigFull 接收并持久化完整配置（网关、Agent、目录树绑定等）
// 只覆盖请求体中显式出现的段，未出现的段沿用当前配置，避免误清空。
func (s *Server) handleConfigFull(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		writeJSON(w, 405, map[string]interface{}{"error": "method not allowed"})
		return
	}

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": "JSON 解析失败: " + err.Error()})
		return
	}
	var body config.Config
	if err := json.Unmarshal(raw, &body); err != nil {
		writeJSON(w, 400, map[string]interface{}{"error": err.Error()})
		return
	}

	cur := s.store.Get()
	_, hasGateway := fields["gateway"]
	_, hasAgents := fields["agents"]
	_, hasTree := fields["tree"]
	_, hasAuth := fields["auth"]
	_, hasDefaultAgent := fields["defaultAgentId"]
	_, hasRepairAgent := fields["repairAgentId"]
	_, hasExportsDir := fields["exportsDir"]
	_, hasDataDir := fields["dataDir"]
	_, hasKeepAlive := fields["keepAlive"]
	_, hasPromptRules := fields["promptRules"]
	_, hasInspector := fields["inspector"]

	// 缺省段必须从当前配置继承。
	//
	// 这里曾有一个严重缺陷：只对 agents/tree/listen/webDist/shell/gateway 做了继承，
	// 而 auth / defaultAgentId / repairAgentId / exportsDir / dataDir / version 被
	// json.Unmarshal 的零值覆盖。于是「只想改网关」的调用（例如 UI 保存网关设置、
	// 或恢复配置的脚本）会**静默关闭登录**（auth.enabled=false），并把
	// defaultAgentId / repairAgentId 清空——用户看到的后果是「打开面板不要密码了」，
	// 属于安全回退级的数据丢失，且极难从现象定位到原因。
	if !hasAgents {
		body.Agents = cur.Agents
	}
	if !hasTree {
		body.Tree = cur.Tree
	}
	if body.Listen == "" {
		body.Listen = cur.Listen
	}
	if body.WebDist == "" {
		body.WebDist = cur.WebDist
	}
	if body.Shell == "" {
		body.Shell = cur.Shell
	}
	if !hasAuth {
		body.Auth = cur.Auth
	}
	if !hasDefaultAgent {
		body.DefaultAgentID = cur.DefaultAgentID
	}
	if !hasRepairAgent {
		body.RepairAgentID = cur.RepairAgentID
	}
	if !hasExportsDir {
		body.ExportsDir = cur.ExportsDir
	}
	if !hasDataDir {
		body.DataDir = cur.DataDir
	}
	// keepAlive 段缺省必须继承：否则「只想改网关」的保存会把注入关掉。
	// Enabled 是布尔值，无法用「零值即缺省」判断，必须看字段是否存在。
	// 请求里给了 keepAlive 但没给 enabled（例如只改 files）时同样保留原开关。
	if !hasKeepAlive {
		body.KeepAlive = cur.KeepAlive
	} else {
		var kaRaw map[string]json.RawMessage
		if err := json.Unmarshal(fields["keepAlive"], &kaRaw); err == nil {
			if _, ok := kaRaw["enabled"]; !ok {
				body.KeepAlive.Enabled = cur.KeepAlive.Enabled
			}
			if _, ok := kaRaw["files"]; !ok {
				body.KeepAlive.Files = cur.KeepAlive.Files
			}
		}
	}

	// promptRules 同理：布尔与字符串都有「零值歧义」，必须按字段是否存在继承。
	// 特别注意 text：用户清空正文是有意义的操作（等于删掉规则），
	// 但「没传 text」不能被当成「清空」。
	if !hasPromptRules {
		body.PromptRules = cur.PromptRules
	} else {
		var prRaw map[string]json.RawMessage
		if err := json.Unmarshal(fields["promptRules"], &prRaw); err == nil {
			if _, ok := prRaw["enabled"]; !ok {
				body.PromptRules.Enabled = cur.PromptRules.Enabled
			}
			if _, ok := prRaw["text"]; !ok {
				body.PromptRules.Text = cur.PromptRules.Text
			}
			if _, ok := prRaw["scope"]; !ok {
				body.PromptRules.Scope = cur.PromptRules.Scope
			}
		}
	}
	if body.PromptRules.Scope == "" {
		body.PromptRules.Scope = "all"
	}

	// inspector 同属「布尔字段有零值歧义」的段：缺省必须继承，
	// 否则「只改网关」的保存会把 10 分钟巡检静默关掉。
	if !hasInspector {
		body.Inspector = cur.Inspector
	} else {
		var insRaw map[string]json.RawMessage
		if err := json.Unmarshal(fields["inspector"], &insRaw); err == nil {
			if _, ok := insRaw["enabled"]; !ok {
				body.Inspector.Enabled = cur.Inspector.Enabled
			}
			if _, ok := insRaw["intervalMinutes"]; !ok {
				body.Inspector.IntervalMinutes = cur.Inspector.IntervalMinutes
			}
			if _, ok := insRaw["lookbackMinutes"]; !ok {
				body.Inspector.LookbackMinutes = cur.Inspector.LookbackMinutes
			}
			if _, ok := insRaw["agentId"]; !ok {
				body.Inspector.AgentID = cur.Inspector.AgentID
			}
			if _, ok := insRaw["autoFix"]; !ok {
				body.Inspector.AutoFix = cur.Inspector.AutoFix
			}
			if _, ok := insRaw["notify"]; !ok {
				body.Inspector.Notify = cur.Inspector.Notify
			}
		}
	}
	body.Inspector.Normalize()
	// version 不随请求体变化：它只表示配置结构版本，由迁移逻辑维护
	body.Version = cur.Version

	// 网关：以当前配置为底，仅覆盖请求体中显式出现的字段
	gw := cur.Gateway
	if hasGateway {
		var gwRaw map[string]json.RawMessage
		if err := json.Unmarshal(fields["gateway"], &gwRaw); err != nil {
			writeJSON(w, 400, map[string]interface{}{"error": "gateway 字段解析失败: " + err.Error()})
			return
		}
		for key, dst := range map[string]interface{}{
			"mode":      &gw.Mode,
			"default":   &gw.Default,
			"localUrl":  &gw.LocalURL,
			"token":     &gw.Token,
			"injectEnv": &gw.InjectEnv,
		} {
			if v, ok := gwRaw[key]; ok {
				if err := json.Unmarshal(v, dst); err != nil {
					writeJSON(w, 400, map[string]interface{}{"error": "字段 " + key + " 格式错误"})
					return
				}
			}
		}
		if v, ok := gwRaw["providers"]; ok {
			var list []config.Provider
			if err := json.Unmarshal(v, &list); err != nil {
				writeJSON(w, 400, map[string]interface{}{"error": "providers 格式错误"})
				return
			}
			gw.Providers = list
		}
	}
	body.Gateway = gw

	// 目录路径统一清理
	for i := range body.Tree {
		if body.Tree[i].Path != "" {
			body.Tree[i].Path = filepath.Clean(body.Tree[i].Path)
		}
	}

	if hasGateway {
		if body.Gateway.Mode == "" {
			body.Gateway.Mode = "unified"
		}
		if body.Gateway.Mode != "unified" && body.Gateway.Mode != "per-agent" {
			writeJSON(w, 400, map[string]interface{}{"error": "未知网关模式: " + body.Gateway.Mode})
			return
		}
		if body.Gateway.LocalURL == "" {
			body.Gateway.LocalURL = cur.Gateway.LocalURL
		}
		body.Gateway.Providers = normalizeProviders(body.Gateway.Providers, cur.Gateway.Providers, w)
		if body.Gateway.Providers == nil {
			return // normalizeProviders 已写错误响应
		}
		if body.Gateway.Default == "" || !providerExists(body.Gateway.Providers, body.Gateway.Default) {
			body.Gateway.Default = ""
			for _, p := range body.Gateway.Providers {
				if p.Enabled {
					body.Gateway.Default = p.ID
					break
				}
			}
			if body.Gateway.Default == "" && len(body.Gateway.Providers) > 0 {
				body.Gateway.Default = body.Gateway.Providers[0].ID
			}
		}
	}

	// Agent 校验：ID 唯一
	agentSeen := map[string]bool{}
	for i := range body.Agents {
		a := &body.Agents[i]
		a.ID = strings.TrimSpace(a.ID)
		if a.ID == "" {
			writeJSON(w, 400, map[string]interface{}{"error": "Agent ID 不能为空"})
			return
		}
		if agentSeen[a.ID] {
			writeJSON(w, 400, map[string]interface{}{"error": "Agent ID 重复: " + a.ID})
			return
		}
		agentSeen[a.ID] = true
		if a.Name == "" {
			a.Name = a.ID
		}
		if a.ProviderID != "" && !providerExists(body.Gateway.Providers, a.ProviderID) {
			// 提供方被删除时断开引用，避免网关路由到不存在的提供方
			a.ProviderID = ""
		}
	}

	if err := s.store.Set(&body); err != nil {
		writeJSON(w, 500, map[string]interface{}{"error": err.Error()})
		return
	}
	// 周期改动必须立即生效：否则「改成 30 分钟」要等重启才生效，
	// 用户会以为设置没保存（同一类问题在 keepAlive 上也踩过）。
	s.ApplyInspector()
	writeJSON(w, 200, publicConfig(s.store.Get()))
}

// publicConfig 返回脱敏后的配置副本（API Key 不下发明文）
func publicConfig(cfg *config.Config) *config.Config {
	cp := *cfg
	cp.Gateway.Providers = append([]config.Provider{}, cfg.Gateway.Providers...)
	for i := range cp.Gateway.Providers {
		cp.Gateway.Providers[i].APIKey = ""
	}
	// nil slice 会被序列化成 null，客户端直接 .filter/.forEach 会崩；
	// 这里统一收敛为空数组，保证「数组字段永远是数组」的契约。
	if cp.Tree == nil {
		cp.Tree = []config.TreeNode{}
	}
	if cp.Agents == nil {
		cp.Agents = []config.Agent{}
	}
	if cp.Gateway.Providers == nil {
		cp.Gateway.Providers = []config.Provider{}
	}
	return &cp
}

// normalizeProviders 校验提供方并沿用留空的 API Key
func normalizeProviders(list, old []config.Provider, w http.ResponseWriter) []config.Provider {
	oldKeys := map[string]string{}
	for _, p := range old {
		oldKeys[p.ID] = p.APIKey
	}
	seen := map[string]bool{}
	out := make([]config.Provider, 0, len(list))
	for _, p := range list {
		p.ID = strings.TrimSpace(p.ID)
		if p.ID == "" {
			writeJSON(w, 400, map[string]interface{}{"error": "提供方 ID 不能为空"})
			return nil
		}
		if seen[p.ID] {
			writeJSON(w, 400, map[string]interface{}{"error": "提供方 ID 重复: " + p.ID})
			return nil
		}
		seen[p.ID] = true
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			p.Name = p.ID
		}
		p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
		p.Protocol = strings.TrimSpace(p.Protocol)
		if p.Protocol == "" {
			p.Protocol = "openai"
		}
		if p.Protocol != "openai" && p.Protocol != "anthropic" && p.Protocol != "both" {
			writeJSON(w, 400, map[string]interface{}{"error": "未知协议: " + p.Protocol + "（仅支持 openai / anthropic / both）"})
			return nil
		}
		p.AuthStyle = strings.ToLower(strings.TrimSpace(p.AuthStyle))
		switch p.AuthStyle {
		case "", "auto", "bearer", "x-api-key", "both":
		default:
			writeJSON(w, 400, map[string]interface{}{"error": "未知鉴权方式: " + p.AuthStyle + "（仅支持 auto / bearer / x-api-key / both）"})
			return nil
		}
		// 模型列表去重去空，保证「单一模型上游」判定可靠
		models := make([]string, 0, len(p.Models))
		seenModel := map[string]bool{}
		for _, m := range p.Models {
			m = strings.TrimSpace(m)
			if m == "" || seenModel[m] {
				continue
			}
			seenModel[m] = true
			models = append(models, m)
		}
		p.Models = models
		key := strings.TrimSpace(p.APIKey)
		switch {
		case key == "__CLEAR__":
			p.APIKey = ""
		case key == "" || key == "__KEEP__":
			p.APIKey = oldKeys[p.ID]
		default:
			p.APIKey = key
		}
		out = append(out, p)
	}
	return out
}

func providerExists(list []config.Provider, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}
