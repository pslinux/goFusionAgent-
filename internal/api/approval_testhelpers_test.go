package api

import (
	"testing"
	"time"

	"fusionagent/internal/agentcore"
)

// 测试辅助：构造一个确认请求 / 等待待确认条目出现 / 取第一条 id。
// 单独一个文件，避免权限测试里塞满等待逻辑而不易读。

func approvalReqForTest() agentcore.ApprovalRequest {
	return agentcore.ApprovalRequest{
		Tool: "write_file", Title: "写入文件 a.txt", Detail: "3 字节", Risk: "medium",
	}
}

func waitPending(t *testing.T, c *agentChat, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		n := len(c.pending)
		c.mu.Unlock()
		if n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待待确认请求超时（期望 %d 条）", want)
}

func firstPendingID(t *testing.T, c *agentChat) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.pending {
		return id
	}
	t.Fatal("没有待确认请求")
	return ""
}