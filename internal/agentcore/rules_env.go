package agentcore

import (
	"os"
	"strings"
)

// RulesFromEnv 返回面板注入的用户提示词规则（未注入时回落到设置）。
//
// 为什么同时看环境变量与设置：环境变量代表「面板此刻的开关」，
// 设置代表「用户在本机 settings.json 里写的默认值」。前者优先，
// 这样在面板里关掉规则能立刻生效，而不是等重启 CLI。
func RulesFromEnv(s *Settings) string {
	if strings.TrimSpace(os.Getenv("FUSION_RULES")) == "1" {
		// 正文从文件读：环境变量只放标志，避免超长/换行被 shell 截断
		if p := strings.TrimSpace(os.Getenv("FUSION_RULES_FILE")); p != "" {
			if b, err := os.ReadFile(p); err == nil {
				return strings.TrimSpace(string(b))
			}
		}
	}
	if s != nil {
		return strings.TrimSpace(s.PromptRules)
	}
	return ""
}
