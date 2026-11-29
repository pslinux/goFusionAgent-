// 升级后置动作表：跨大版本升级后需要工具自身做一次迁移/校准的场景。
// 返回空串表示该 Agent 无需后置处理。
package api

// postUpgradeCommand 返回某个 Agent 升级后应额外执行的命令。
// 只收录「不执行就会直接拒绝启动」的确定场景；不做任何猜测性操作。
func postUpgradeCommand(agentID string) string {
	switch agentID {
	case "openclaw":
		// openclaw 跨版本升级会带动本地 sqlite schema 变更（如 v23）。
		// 不迁移时它会直接报 "schema migration pending ... run openclaw doctor --fix"。
		return "openclaw doctor --fix"
	}
	return ""
}
