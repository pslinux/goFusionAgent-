package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"fusionagent/internal/config"
)

// 回归背景：用户要求「把默认修复工具设为 codex」。
// 此前系统只有 defaultAgentId（决定新终端用谁），没有「谁负责修别人」的概念，
// 修复一律由内置 fusion 代劳。这里锁定新语义（D-101）：
//   - repairAgentId 与 defaultAgentId 互相独立
//   - 只能设成真实存在且可用的 Agent
//   - 内置 fusion 永远可作为兜底

// 内置 fusion 应可被设为修复工具（它永远可用）。
func TestSetRepairAgentBuiltin(t *testing.T) {
	s, st := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/agents/fusion/repair-agent", nil)
	s.handleSetRepairAgent(rec, req, "fusion")

	if rec.Code != 200 {
		t.Fatalf("内置 fusion 应可设为修复工具，got %d: %s", rec.Code, rec.Body.String())
	}
	if got := st.Get().RepairAgentID; got != "fusion" {
		t.Fatalf("RepairAgentID 应为 fusion，实际 %q", got)
	}
}

// 不存在的 Agent 必须 404。
func TestSetRepairAgentUnknown(t *testing.T) {
	s, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/agents/no-such-agent/repair-agent", nil)
	s.handleSetRepairAgent(rec, req, "no-such-agent")
	if rec.Code != 404 {
		t.Fatalf("未知 Agent 应 404，got %d", rec.Code)
	}
}

// 未安装的 Agent 不能当修复工具：救援通道不能本身不可用。
func TestSetRepairAgentRequiresInstalledCommand(t *testing.T) {
	s, st := newTestServer(t, func(c *config.Config) {
		c.Agents = append(c.Agents, config.Agent{
			ID: "ghost-agent", Name: "Ghost", Command: "definitely-not-a-real-command-xyz",
		})
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/agents/ghost-agent/repair-agent", nil)
	s.handleSetRepairAgent(rec, req, "ghost-agent")
	if rec.Code != 400 {
		t.Fatalf("未安装的 Agent 应 400，got %d: %s", rec.Code, rec.Body.String())
	}
	if got := st.Get().RepairAgentID; got == "ghost-agent" {
		t.Fatal("校验失败时不得写入配置")
	}
}

// GET 应返回 405（只允许 POST）。
func TestSetRepairAgentMethodNotAllowed(t *testing.T) {
	s, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/agents/fusion/repair-agent", nil)
	s.handleSetRepairAgent(rec, req, "fusion")
	if rec.Code != 405 {
		t.Fatalf("GET 应 405，got %d", rec.Code)
	}
}

// agentDefaults 必须同时暴露 defaultAgentId 与 repairAgentId。
func TestAgentDefaultsExposeBothIDs(t *testing.T) {
	s, st := newTestServer(t, func(c *config.Config) {
		c.DefaultAgentID = "fusion"
		c.RepairAgentID = "fusion"
	})
	out := s.agentDefaults()
	if out["defaultAgentId"] != "fusion" {
		t.Fatalf("defaultAgentId 异常：%v", out["defaultAgentId"])
	}
	if out["repairAgentId"] != "fusion" {
		t.Fatalf("repairAgentId 异常：%v", out["repairAgentId"])
	}
	if _, ok := out["repairAgent"]; !ok {
		t.Fatal("应返回 repairAgent 详情")
	}
	_ = st
}

// Normalize 必须把指向不存在 Agent 的 repairAgentId 回落到 fusion。
// 修复是「其它 Agent 坏掉时的兜底」，它本身不能是坏值。
func TestRepairAgentFallsBackWhenInvalid(t *testing.T) {
	c := config.Default()
	c.RepairAgentID = "no-such-agent"
	c.Normalize()
	if c.RepairAgentID != "fusion" {
		t.Fatalf("无效 repairAgentId 应回落 fusion，实际 %q", c.RepairAgentID)
	}

	c2 := config.Default()
	c2.RepairAgentID = ""
	c2.Normalize()
	if c2.RepairAgentID != "fusion" {
		t.Fatalf("空 repairAgentId 应填 fusion，实际 %q", c2.RepairAgentID)
	}
}

// 序列化检查：新字段必须能被 JSON 读写（否则前端拿不到）。
func TestRepairAgentIDJSONRoundTrip(t *testing.T) {
	c := config.Default()
	c.RepairAgentID = "codex"
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back config.Config
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.RepairAgentID != "codex" {
		t.Fatalf("JSON 往返后 repairAgentId 丢失，实际 %q", back.RepairAgentID)
	}
}
