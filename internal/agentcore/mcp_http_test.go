package agentcore

import "testing"

// TestMCPHTTPTransport 用真实 HTTP 服务验证 http 类型的 MCP 客户端。
//
// 为什么必须实测：`mcp add --type http` 如果只是把配置写进文件、运行时却
// 连不上，用户会得到「配置看起来成功、工具永远不可用」的最差体验。
// 这个用例起一个最小 JSON-RPC 服务，走完 initialize → tools/list → tools/call。
func TestMCPHTTPTransport(t *testing.T) {
	url := startStubMCPHTTP(t)
	c, err := startMCP("stub", MCPServer{Type: "http", URL: url})
	if err != nil {
		t.Fatalf("startMCP(http) 失败：%v", err)
	}
	defer c.close()

	if got := c.toolCount(); got != 1 {
		t.Fatalf("tools = %d, want 1", got)
	}
	if c.tools[0].Name != "echo" {
		t.Fatalf("tool name = %q", c.tools[0].Name)
	}

	out, err := c.call(t.Context(), "echo", map[string]any{"msg": "hi"})
	if err != nil {
		t.Fatalf("call 失败：%v", err)
	}
	if out != `ECHO:{"msg":"hi"}` {
		t.Fatalf("out = %q", out)
	}
}

// TestMCPHTTPTransportError 服务端返回 JSON-RPC error 时必须转成 error，
// 而不是把错误对象当成正常结果返回给模型。
func TestMCPHTTPTransportError(t *testing.T) {
	url := startStubMCPHTTP(t)
	c, err := startMCP("stub", MCPServer{Type: "http", URL: url})
	if err != nil {
		t.Fatalf("startMCP 失败：%v", err)
	}
	defer c.close()

	if _, err := c.request("no/such-method", map[string]any{}, 5_000_000_000); err == nil {
		t.Fatal("未知方法应返回错误")
	}
}

// TestMCPHTTPMissingURL http 类型缺 URL 必须直接报错。
func TestMCPHTTPMissingURL(t *testing.T) {
	if _, err := startMCP("x", MCPServer{Type: "http"}); err == nil {
		t.Fatal("缺 URL 应报错")
	}
}