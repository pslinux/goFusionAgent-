package terminal

import (
	"strings"
	"testing"
)

// 未安装的 Agent 会回退 shell 并给出警告；该警告必须出现在
// 「首次横幅」和「后续重连回放的横幅」两处，否则刷新页面后用户看不到原因。
func TestBannerCarriesFallbackWarning(t *testing.T) {
	m := NewManager("")
	defer m.CloseAll()

	sess, _, err := m.Create(Spec{ID: "fallback", Dir: ".", Command: "definitely-not-a-real-cli-xyz"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.Contains(sess.Banner(), "未找到命令") {
		t.Fatalf("banner should warn about missing command: %q", sess.Banner())
	}

	subID, backlog, _ := sess.Subscribe()
	defer sess.Unsubscribe(subID)

	found := false
	for _, msg := range backlog {
		if msg.Type != "banner" {
			continue
		}
		if !strings.Contains(msg.Data, "未找到命令") {
			continue
		}
		found = true
		if !strings.Contains(msg.Data, "回退到") {
			t.Fatalf("warning lost the fallback hint: %q", msg.Data)
		}
	}
	if !found {
		t.Fatal("replayed banner should carry the fallback warning")
	}
}

func TestBannerWithoutWarning(t *testing.T) {
	m := NewManager("")
	defer m.CloseAll()

	command, args := echoCommand("banner-ok")
	sess, _, err := m.Create(Spec{ID: "ok", Dir: ".", AgentName: "Echo", Model: "m1", Command: command, Args: args})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	b := sess.Banner()
	if strings.Contains(b, "⚠") || strings.Contains(b, "未找到命令") {
		t.Fatalf("unexpected warning for resolvable command: %q", b)
	}
	for _, want := range []string{"Agent: Echo", "模型: m1", "命令: " + command} {
		if !strings.Contains(b, want) {
			t.Fatalf("banner missing %q: %q", want, b)
		}
	}
}
