package agentcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// mcpClient 是一个 MCP（Model Context Protocol）stdio 客户端。
//
// 实现了 MCP 的最小可用子集：
//   - initialize / notifications/initialized
//   - tools/list
//   - tools/call
//
// 之所以自己实现而不引入 SDK：本产品要保持「零外部依赖、单二进制」，
// 且我们只需要工具调用这一条链路。
type mcpClient struct {
	name string
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader

	// http 模式（type=http）：不走子进程，直接 POST JSON-RPC
	httpURL     string
	httpHeaders map[string]string
	sessionID   string
	http        *http.Client

	mu      sync.Mutex
	nextID  int
	pending map[int]chan json.RawMessage

	tools  []mcpToolInfo
	closed bool
	err    error
}

type mcpToolInfo struct {
	Name   string         `json:"name"`
	Desc   string         `json:"description"`
	Schema map[string]any `json:"inputSchema"`
}

func startMCP(name string, cfg MCPServer) (*mcpClient, error) {
	// http 类型：没有子进程，握手走 HTTP POST
	if strings.EqualFold(strings.TrimSpace(cfg.Type), "http") || (cfg.Command == "" && cfg.URL != "") {
		return startMCPHTTP(name, cfg)
	}
	cmd := exec.Command(cfg.Command, cfg.Args...)
	cmd.Env = append(baseEnv(), "MCP_SERVER_NAME="+name)
	for k, v := range cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &mcpClient{
		name: name, cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20),
		pending: map[int]chan json.RawMessage{},
	}
	go c.readLoop()

	// 握手
	initParams := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "fusionagent", "version": "2.5"},
	}
	if _, err := c.request("initialize", initParams, 20*time.Second); err != nil {
		c.close()
		return nil, fmt.Errorf("initialize 失败：%w", err)
	}
	_ = c.notify("notifications/initialized", map[string]any{})
	raw, err := c.request("tools/list", map[string]any{}, 20*time.Second)
	if err != nil {
		c.close()
		return nil, fmt.Errorf("tools/list 失败：%w", err)
	}
	var listed struct {
		Tools []mcpToolInfo `json:"tools"`
	}
	_ = json.Unmarshal(raw, &listed)
	c.tools = listed.Tools
	return c, nil
}

func (c *mcpClient) alive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed
}

// startMCPHTTP 连一个 MCP over HTTP 服务（agy: `mcp add --type http <name> <url>`）。
//
// 只实现 Streamable-HTTP 的最小闭环：POST JSON-RPC，用响应体拿结果，
// 并记住 Mcp-Session-Id 供后续请求复用。之所以不引 SDK：与 stdio 同理，
// 保持零外部依赖。
func startMCPHTTP(name string, cfg MCPServer) (*mcpClient, error) {
	if strings.TrimSpace(cfg.URL) == "" {
		return nil, fmt.Errorf("http 类型的 MCP 服务缺少 url")
	}
	c := &mcpClient{
		name: name, httpURL: strings.TrimSpace(cfg.URL), httpHeaders: cfg.Headers,
		pending: map[int]chan json.RawMessage{},
		http:    &http.Client{Timeout: 0},
	}
	initParams := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "fusionagent", "version": "2.5"},
	}
	if _, err := c.request("initialize", initParams, 20*time.Second); err != nil {
		return nil, fmt.Errorf("initialize 失败：%w", err)
	}
	_ = c.notify("notifications/initialized", map[string]any{})
	raw, err := c.request("tools/list", map[string]any{}, 20*time.Second)
	if err != nil {
		return nil, fmt.Errorf("tools/list 失败：%w", err)
	}
	var listed struct {
		Tools []mcpToolInfo `json:"tools"`
	}
	_ = json.Unmarshal(raw, &listed)
	c.tools = listed.Tools
	return c, nil
}

// postHTTP 发一次 JSON-RPC over HTTP，返回原始响应体。
// 通知类请求（无 id）返回空。
func (c *mcpClient) postHTTP(payload map[string]any, timeout time.Duration) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.httpURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.httpHeaders {
		req.Header.Set(k, v)
	}
	c.mu.Lock()
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.mu.Unlock()

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d：%s", resp.StatusCode, oneLine(string(raw), 200))
	}
	if len(raw) == 0 {
		return nil, nil
	}
	// 服务端可能回 SSE（event: message / data: {...}）：取出 data 行里最后一条 JSON-RPC
	if ct := resp.Header.Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "data:") {
				raw = []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
	}
	return json.RawMessage(raw), nil
}

func (c *mcpClient) toolCount() int { return len(c.tools) }

func (c *mcpClient) readLoop() {
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			c.fail(err)
			return
		}
		line = trimSpaceBytes(line)
		if len(line) == 0 {
			continue
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
			Method string `json:"method"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if msg.Method != "" {
			// 服务端主动请求（如 sampling / roots）：一律回空结果，避免卡住
			if msg.ID != nil {
				c.mu.Lock()
				_, _ = c.in.Write([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`+"\n", string(msg.ID))))
				c.mu.Unlock()
			}
			continue
		}
		var id int
		if len(msg.ID) > 0 && json.Unmarshal(msg.ID, &id) == nil {
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch != nil {
				if msg.Error != nil {
					ch <- json.RawMessage(fmt.Sprintf(`{"__error":%q}`, msg.Error.Message))
				} else {
					ch <- msg.Result
				}
			}
		}
	}
}

func (c *mcpClient) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.err = err
	for id, ch := range c.pending {
		ch <- json.RawMessage(fmt.Sprintf(`{"__error":%q}`, "连接已断开"))
		delete(c.pending, id)
	}
}

func (c *mcpClient) request(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	// http 模式：同步请求，不需要 pending 通道
	if c.isHTTP() {
		c.mu.Lock()
		c.nextID++
		id := c.nextID
		c.mu.Unlock()
		raw, err := c.postHTTP(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": method, "params": params,
		}, timeout)
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("%s 返回空响应", method)
		}
		var probe struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Error != nil {
			return nil, fmt.Errorf("%s", probe.Error.Message)
		}
		// 直接把整个 envelope 的 result 取出来（没有 result 时原样返回）
		var env struct {
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(raw, &env) == nil && len(env.Result) > 0 {
			return env.Result, nil
		}
		return raw, nil
	}

	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("连接已关闭")
		}
		return nil, err
	}
	c.nextID++
	id := c.nextID
	ch := make(chan json.RawMessage, 1)
	c.pending[id] = ch
	payload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	_, werr := c.in.Write(append(payload, '\n'))
	c.mu.Unlock()
	if werr != nil {
		return nil, werr
	}
	select {
	case res := <-ch:
		var probe struct {
			Err string `json:"__error"`
		}
		if json.Unmarshal(res, &probe) == nil && probe.Err != "" {
			return nil, fmt.Errorf("%s", probe.Err)
		}
		return res, nil
	case <-time.After(timeout):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("等待 %s 响应超时（%s）", method, timeout)
	}
}

func (c *mcpClient) notify(method string, params any) error {
	if c.isHTTP() {
		_, err := c.postHTTP(map[string]any{"jsonrpc": "2.0", "method": method, "params": params}, 20*time.Second)
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return fmt.Errorf("连接已关闭")
	}
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	_, err := c.in.Write(append(payload, '\n'))
	return err
}

func (c *mcpClient) call(ctx context.Context, tool string, args map[string]any) (string, error) {
	type res struct {
		raw json.RawMessage
		err error
	}
	done := make(chan res, 1)
	go func() {
		raw, err := c.request("tools/call", map[string]any{"name": tool, "arguments": args}, 120*time.Second)
		done <- res{raw, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-done:
		if r.err != nil {
			return "", r.err
		}
		var out struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		}
		if json.Unmarshal(r.raw, &out) != nil {
			return string(r.raw), nil
		}
		var sb strings.Builder
		for _, p := range out.Content {
			if p.Type == "text" && p.Text != "" {
				sb.WriteString(p.Text)
				sb.WriteString("\n")
			}
		}
		text := strings.TrimSpace(sb.String())
		if text == "" {
			text = string(r.raw)
		}
		if out.IsError {
			return "", fmt.Errorf("%s", text)
		}
		return text, nil
	}
}

func (c *mcpClient) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	in := c.in
	c.mu.Unlock()
	if in != nil {
		_ = in.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
}

// isHTTP 判断本客户端走 HTTP 传输（此时没有子进程）。
func (c *mcpClient) isHTTP() bool { return c.httpURL != "" }

func trimSpaceBytes(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	return b
}

var _ = os.Environ
