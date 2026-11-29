package api

import "fusionagent/internal/config"

// hasAgentID 判断 Agent 列表里是否包含指定 ID（测试辅助）。
func hasAgentID(list []config.Agent, id string) bool {
	for _, a := range list {
		if a.ID == id {
			return true
		}
	}
	return false
}
