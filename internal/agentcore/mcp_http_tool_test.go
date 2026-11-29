package agentcore

import (
	"context"
	"strings"
	"testing"
)

// TestMCPHTTPToolReachesToolTable 验证 http 类型的 MCP 工具能真正出现在
// 工具表并可被调用 —— 只验证「能连上」是不够的：用户真正感知的是
// 「模型能不能用这个工具」。这是 `mcp add --type http` 的验收点。
func TestMCPHTTPToolReachesToolTable(t *testing.T) {
	url := startStubMCPHTTP(t)

	s := DefaultSettings()
	s.MCPServers = map[string]MCPServer{
		"web": {Type: "http", URL: url},
	}
	rt := NewRuntime(s, t.TempDir(), AutoApprover{})
	defer rt.Close()

	defs := rt.ToolDefs()
	name := ""
	for _, d := range defs {
		if strings.HasPrefix(d.Name, "web__") {
			name = d.Name
			break
		}
	}
	if name != "web__echo" {
		t.Fatalf("http MCP 工具未并入工具表：%v", toolNames(defs))
	}

	out, err := rt.Execute(context.Background(), ToolCall{Name: name, Args: `{"text":"hi"}`})
	if err != nil {
		t.Fatalf("调用失败：%v", err)
	}
	if !strings.Contains(out, "ECHO:") {
		t.Fatalf("out = %q", out)
	}
}

// TestMCPDisabledServerNotStarted disabled 的服务不该被启动，也不该贡献工具。
func TestMCPDisabledServerNotStarted(t *testing.T) {
	s := DefaultSettings()
	s.MCPServers = map[string]MCPServer{
		// 指向一个必然失败的地址：如果被启动了，工具数会不对或状态里出现 failed
		"off": {Type: "http", URL: "http://127.0.0.1:1/never", Disabled: true},
	}
	rt := NewRuntime(s, t.TempDir(), AutoApprover{})
	defer rt.Close()

	for _, d := range rt.ToolDefs() {
		if strings.HasPrefix(d.Name, "off__") {
			t.Fatalf("已禁用的 MCP 不应贡献工具：%s", d.Name)
		}
	}
}