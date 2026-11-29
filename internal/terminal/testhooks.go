package terminal

import "time"

// InjectExitedForTest 在 Manager 里放一个「已退出」的会话条目。
//
// 为什么需要它：巡检要判「终端异常退出」，若不能在不启动真实 PTY 的前提下
// 造出这种状态，测试就只能靠启子进程 + 等退出码，既慢又不稳（Windows 上尤甚）。
// 该方法只在本包与测试中使用，不暴露给 HTTP 层。
func (m *Manager) InjectExitedForTest(id, agentName string, exitCode int) {
	if id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &Session{
		ID:          id,
		Dir:         ".",
		AgentID:     "test-agent",
		AgentName:   agentName,
		CommandLine: agentName,
		ring:        newRingBuffer(1024),
		subs:        map[int]chan Message{},
		status:      "exited",
		exitCode:    exitCode,
		startedAt:   time.Now().Add(-time.Minute),
		cols:        100,
		rows:        30,
		done:        true,
		drained:     make(chan struct{}),
	}
	close(s.drained)
	m.sessions[id] = s
}
