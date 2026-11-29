package api

import (
	"encoding/json"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"fusionagent/internal/config"
)

// 批量版本探测必须并发，否则 13 个 CLI 串行 spawn 要 15~32 秒（实测），
// 修复流程与界面刷新都会调它，叠起来让一次修复看上去卡死几分钟。
func TestAgentsVersionsProbesInParallel(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	var calls int32
	var inFlight, maxInFlight int32
	srv.probeVersionFn = func(ref agentRef) AgentVersionInfo {
		atomic.AddInt32(&calls, 1)
		n := atomic.AddInt32(&inFlight, 1)
		for {
			old := atomic.LoadInt32(&maxInFlight)
			if n <= old || atomic.CompareAndSwapInt32(&maxInFlight, old, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond) // 模拟 spawn 一个 CLI
		atomic.AddInt32(&inFlight, -1)
		return AgentVersionInfo{AgentID: ref.ID, AgentName: ref.Name, Installed: true, Version: "1.0.0"}
	}

	start := time.Now()
	rec := httptest.NewRecorder()
	srv.handleAgentsVersions(rec, httptest.NewRequest("GET", "/api/agents/versions", nil))
	cost := time.Since(start)

	var body struct {
		Items  []AgentVersionInfo `json:"items"`
		Cached bool               `json:"cached"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	n := int(atomic.LoadInt32(&calls))
	if n < 12 {
		t.Fatalf("应探测 >= 12 个 Agent，实际 %d", n)
	}
	if len(body.Items) < 12 {
		t.Fatalf("应返回 >= 12 条，实际 %d", len(body.Items))
	}
	if body.Cached {
		t.Error("首次请求不应命中缓存")
	}
	// 串行的话 13*40ms = 520ms；并发上限 8 时应接近 80~160ms。
	if cost > 400*time.Millisecond {
		t.Errorf("探测没有并发：13 个 × 40ms 耗时 %v", cost)
	}
	if max := atomic.LoadInt32(&maxInFlight); max < 2 {
		t.Errorf("同时只有 %d 个探测在跑，未并发", max)
	}
	if max := atomic.LoadInt32(&maxInFlight); max > int32(agentVersionProbeLimit) {
		t.Errorf("并发数 %d 超过上限 %d", max, agentVersionProbeLimit)
	}
}

// 顺序必须与配置一致：并发写入切片时最容易把顺序搞乱，
// 而前端按 agentId 建 map、按配置顺序渲染，错序会让版本号显示到别的 Agent 上。
func TestAgentsVersionsKeepsConfigOrder(t *testing.T) {
	srv, st := newTestServer(t, nil)
	srv.probeVersionFn = func(ref agentRef) AgentVersionInfo {
		// 故意让先发的请求更慢，串行实现会因此错序
		if ref.ID == "codex" {
			time.Sleep(30 * time.Millisecond)
		}
		return AgentVersionInfo{AgentID: ref.ID, Installed: true}
	}
	rec := httptest.NewRecorder()
	srv.handleAgentsVersions(rec, httptest.NewRequest("GET", "/api/agents/versions", nil))

	var body struct {
		Items []AgentVersionInfo `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	cfg := st.Get()
	if len(body.Items) != len(cfg.Agents) {
		t.Fatalf("条数 %d != 配置 %d", len(body.Items), len(cfg.Agents))
	}
	for i, a := range cfg.Agents {
		if body.Items[i].AgentID != a.ID {
			t.Fatalf("第 %d 条应是 %s，实际 %s", i, a.ID, body.Items[i].AgentID)
		}
	}
}

// 短时间内的重复请求应命中缓存（不打爆本机进程）；
// 带 ?fresh=1 时必须强制重新探测，否则「检查更新」按钮永远显示旧版本。
func TestAgentsVersionsCacheAndFresh(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	var calls int32
	srv.probeVersionFn = func(ref agentRef) AgentVersionInfo {
		atomic.AddInt32(&calls, 1)
		return AgentVersionInfo{AgentID: ref.ID, Installed: true, Version: "1.0.0"}
	}

	hit := func(url string) bool {
		rec := httptest.NewRecorder()
		srv.handleAgentsVersions(rec, httptest.NewRequest("GET", url, nil))
		var body struct {
			Cached bool `json:"cached"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return body.Cached
	}

	if hit("/api/agents/versions") {
		t.Fatal("首次不应命中缓存")
	}
	first := atomic.LoadInt32(&calls)
	if first < 12 {
		t.Fatalf("首次应探测全部，实际 %d 次", first)
	}
	if !hit("/api/agents/versions") {
		t.Error("第二次应命中缓存")
	}
	if got := atomic.LoadInt32(&calls); got != first {
		t.Errorf("命中缓存时不应再探测：%d → %d", first, got)
	}
	if hit("/api/agents/versions?fresh=1") {
		t.Error("fresh=1 不应命中缓存")
	}
	if got := atomic.LoadInt32(&calls); got <= first {
		t.Errorf("fresh=1 应重新探测：%d → %d", first, got)
	}
}

// 超时不是故障：把「实测超时」判成 fail 会让 verdict 变 broken，
// 进而触发「按需升级」的联网重装（几分钟），用户看到的是修复卡死（repair-e2e 274s）。
// 这里直接验证判据本身：超时由 ctx.Err() 决定，而不是靠猜退出码。
func TestSmokeTimeoutDetectedByContext(t *testing.T) {
	if _, _, timedOut := runAgentSmoke(
		&config.Config{}, config.Agent{ID: "x"},
		"ping -n 10 127.0.0.1 >nul", 150*time.Millisecond,
	); !timedOut {
		t.Error("超时被杀应返回 timedOut=true")
	}
	// 正常退出：不能误判成超时，否则真故障会被吞成 skip
	if _, _, timedOut := runAgentSmoke(
		&config.Config{}, config.Agent{ID: "x"}, "exit /b 0", 30*time.Second,
	); timedOut {
		t.Error("正常退出不应判为超时")
	}
}

// 超时文案要写清「不是故障」，否则用户照样会去点升级。
func TestSmokeTimeoutDetailIsNotFailure(t *testing.T) {
	d := timeoutText(120 * time.Second)
	if d != "120 秒" {
		t.Errorf("120s 应格式化成「120 秒」，实际 %q", d)
	}
	if timeoutText(1500*time.Millisecond) == "" {
		t.Error("非整秒时长也要有文案")
	}
}