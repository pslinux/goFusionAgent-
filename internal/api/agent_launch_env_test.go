package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"fusionagent/internal/config"
)

// envMap 把 launch-env 响应折叠成 map，便于断言。
func envMap(t *testing.T, body []byte) (map[string]interface{}, map[string]map[string]interface{}) {
	t.Helper()
	var out struct {
		Model string `json:"model"`
		Vars  []struct {
			Key      string `json:"key"`
			Value    string `json:"value"`
			Masked   bool   `json:"masked"`
			ValueLen int    `json:"valueLen"`
			Cleared  bool   `json:"cleared"`
		} `json:"vars"`
		InjectEnv bool `json:"injectEnv"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("响应不是合法 JSON: %v body=%s", err, string(body))
	}
	vars := map[string]map[string]interface{}{}
	for _, v := range out.Vars {
		vars[v.Key] = map[string]interface{}{
			"value": v.Value, "masked": v.Masked, "valueLen": v.ValueLen, "cleared": v.Cleared,
		}
	}
	return map[string]interface{}{
		"model": out.Model, "injectEnv": out.InjectEnv,
	}, vars
}

// TestLaunchEnvInjectsButHidesToken 锁定 launch-env 的契约：
//
//  1. 该接口必须返回 gatewayEnv 的**完整**变量集（E2E 靠它复现面板真实行为，
//     手写副本会漂移——曾经漏掉 ANTHROPIC_MODEL 等）；
//  2. 令牌绝不能明文回传，只给长度；
//  3. 显式置空的变量（GOOGLE_API_KEY）必须保留空值语义而不是被省略，
//     否则 E2E 无法断言「不会被系统里的别家 Key 覆盖」。
func TestLaunchEnvInjectsButHidesToken(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.InjectEnv = true
		c.Gateway.LocalURL = "http://127.0.0.1:8890"
		c.Gateway.Token = "secret-token-xyz"
		c.Gateway.Providers[0].Models = []string{"m-one"}
	})
	rec := httptest.NewRecorder()
	srv.handleLaunchEnv(rec, httptest.NewRequest(http.MethodGet, "/api/agents/claude-code/launch-env", nil), "claude-code")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	meta, vars := envMap(t, rec.Body.Bytes())

	// 1) 关键变量齐全（这是「手写副本」最容易漏的部分）
	for _, k := range []string{
		"OPENAI_BASE_URL", "OPENAI_API_BASE", "OPENAI_API_KEY",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY",
		"GOOGLE_GEMINI_BASE_URL", "GOOGLE_GENAI_BASE_URL", "GEMINI_API_KEY",
		"FUSION_GATEWAY", "FUSION_AGENT_ID", "FUSION_AGENT_MODEL",
		"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL",
		"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
	} {
		if _, ok := vars[k]; !ok {
			t.Fatalf("缺少变量 %s（说明 launch-env 与 gatewayEnv 不一致）", k)
		}
	}

	// 2) 令牌只给长度
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "GEMINI_API_KEY"} {
		v := vars[k]
		if v["masked"] != true {
			t.Fatalf("%s 未打码: %+v", k, v)
		}
		if v["value"] != "" {
			t.Fatalf("%s 泄露了明文: %+v", k, v)
		}
		if v["valueLen"] != len("secret-token-xyz") {
			t.Fatalf("%s valueLen = %v", k, v["valueLen"])
		}
	}

	// 3) 显式置空：必须存在且 cleared=true、value 为空串
	for _, k := range []string{"GOOGLE_API_KEY", "GOOGLE_GENAI_API_KEY"} {
		v, ok := vars[k]
		if !ok {
			t.Fatalf("%s 缺失（必须显式置空，否则会继承系统里的别家 Key）", k)
		}
		if v["cleared"] != true || v["value"] != "" {
			t.Fatalf("%s 未标记为置空: %+v", k, v)
		}
	}

	// 4) 模型与 Agent 身份正确落位
	if vars["FUSION_AGENT_ID"]["value"] != "claude-code" {
		t.Fatalf("FUSION_AGENT_ID = %v", vars["FUSION_AGENT_ID"]["value"])
	}
	// 优先级：Agent 自身绑定的 model 先于「提供方首个模型」。
	// claude-code 内置绑定了 claude-sonnet-*，所以这里应是它，而不是 provider 的 m-one。
	if meta["model"] != "claude-sonnet-4-20250514" {
		t.Fatalf("model = %v（应取 Agent 绑定模型，而非提供方首个模型）", meta["model"])
	}
	if vars["ANTHROPIC_MODEL"]["value"] != meta["model"] {
		t.Fatalf("ANTHROPIC_MODEL = %v 与 model=%v 不一致", vars["ANTHROPIC_MODEL"]["value"], meta["model"])
	}
}

// TestLaunchEnvModelOverrideViaQuery 查询参数 ?model= 必须能覆盖 Agent 绑定模型，
// 这是 E2E「把各 Agent 指到桩提供方」的入口。
func TestLaunchEnvModelOverrideViaQuery(t *testing.T) {
	srv, _ := newTestServer(t, func(c *config.Config) {
		c.Gateway.InjectEnv = true
		c.Gateway.LocalURL = "http://127.0.0.1:8890"
		c.Gateway.Token = "tok"
	})
	rec := httptest.NewRecorder()
	srv.handleLaunchEnv(rec,
		httptest.NewRequest(http.MethodGet, "/api/agents/claude-code/launch-env?model=stub-model", nil),
		"claude-code")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	meta, vars := envMap(t, rec.Body.Bytes())
	if meta["model"] != "stub-model" {
		t.Fatalf("model = %v（应被查询参数覆盖）", meta["model"])
	}
	if vars["ANTHROPIC_MODEL"]["value"] != "stub-model" {
		t.Fatalf("ANTHROPIC_MODEL = %v", vars["ANTHROPIC_MODEL"]["value"])
	}
}

// TestLaunchEnvNoOAuthOnlyAgent 锁定 v2.5 的移除决定：
// 必须 Google 登录的 agy 条目已删除；antigravity-key（gemini CLI 承载）仍必须注入网关变量。
func TestLaunchEnvNoOAuthOnlyAgent(t *testing.T) {
	srv, st := newTestServer(t, func(c *config.Config) {
		c.Gateway.InjectEnv = true
		c.Gateway.LocalURL = "http://127.0.0.1:8890"
		c.Gateway.Token = "tok"
	})
	// 已移除：不再有 antigravity 条目
	for _, a := range st.Get().Agents {
		if a.ID == "antigravity" && a.Builtin {
			t.Fatalf("内置 antigravity（需 Google 登录）应已移除")
		}
	}
	// 保留的免登录变体必须注入网关
	rec := httptest.NewRecorder()
	srv.handleLaunchEnv(rec, httptest.NewRequest(http.MethodGet, "/api/agents/antigravity-key/launch-env", nil), "antigravity-key")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	meta, vars := envMap(t, rec.Body.Bytes())
	if skip, _ := meta["skipped"].(bool); skip {
		t.Fatalf("antigravity-key 必须注入网关变量（skipped 应为 false）")
	}
	for _, k := range []string{"OPENAI_BASE_URL", "ANTHROPIC_BASE_URL", "GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL"} {
		if _, ok := vars[k]; !ok {
			t.Fatalf("antigravity-key 缺少注入变量 %s", k)
		}
	}
}

// TestLaunchEnvUnknownAgent404 未知 Agent 必须 404，而不是返回空变量集。
func TestLaunchEnvUnknownAgent404(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleLaunchEnv(rec, httptest.NewRequest(http.MethodGet, "/api/agents/nope/launch-env", nil), "nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d（应为 404）", rec.Code)
	}
}

// TestLaunchEnvRejectsPost 只读接口不接受写方法。
func TestLaunchEnvRejectsPost(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.handleLaunchEnv(rec, httptest.NewRequest(http.MethodPost, "/api/agents/fusion/launch-env", nil), "fusion")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d（应为 405）", rec.Code)
	}
}
