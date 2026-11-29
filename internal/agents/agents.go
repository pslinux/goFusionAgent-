package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"fusionagent/internal/config"
)

// Service 提供 Agent 工具的能力查询与增删改
type Service struct {
	cfg *config.Config
}

func New(cfg *config.Config) *Service { return &Service{cfg: cfg} }

// List 返回全部 Agent
func (s *Service) List() []config.Agent { return s.cfg.Agents }

// Get 取单个 Agent
func (s *Service) Get(id string) (config.Agent, bool) {
	for _, a := range s.cfg.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return config.Agent{}, false
}

// Upsert 新增或更新（内置 Agent 保护：不可删除，可改配置）
func (s *Service) Upsert(a config.Agent) error {
	a.ID = strings.TrimSpace(a.ID)
	if a.ID == "" {
		// 明确提示原因：前端曾因纯中文名推导出空 ID，只看到 400 无法自查
		return errors.New("agent id 不能为空（请填写 ID，或使用来源为英文的名称以便自动生成）")
	}
	if !validID(a.ID) {
		return errors.New("agent id 只能包含字母、数字、短横线或下划线: " + a.ID)
	}
	if strings.TrimSpace(a.Name) == "" {
		a.Name = a.ID
	}
	for i := range s.cfg.Agents {
		if s.cfg.Agents[i].ID == a.ID {
			a.Builtin = s.cfg.Agents[i].Builtin // 保留内置标记
			s.cfg.Agents[i] = a
			return nil
		}
	}
	s.cfg.Agents = append(s.cfg.Agents, a)
	return nil
}

// validID 校验 Agent ID 字符集：避免空格/斜杠/中文等导致 URL 编码与查找异常
func validID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// Delete 删除（内置不可删除）
func (s *Service) Delete(id string) error {
	for i, a := range s.cfg.Agents {
		if a.ID == id {
			if a.Builtin {
				return errors.New("内置 Agent 不可删除")
			}
			s.cfg.Agents = append(s.cfg.Agents[:i], s.cfg.Agents[i+1:]...)
			return nil
		}
	}
	return errors.New("agent 不存在")
}

// Resolve 根据目录树选择该目录绑定的 Agent（最长路径段前缀匹配）
func (s *Service) Resolve(dir string, tree []config.TreeNode) (config.Agent, bool) {
	best := -1
	agentID := ""
	for _, n := range tree {
		if n.Path == "" || !Within(dir, n.Path) {
			continue
		}
		if l := len(filepath.Clean(n.Path)); l > best {
			best = l
			agentID = n.AgentID
		}
	}
	if agentID == "" {
		for _, a := range s.cfg.Agents {
			if a.Builtin {
				return a, true
			}
		}
		if len(s.cfg.Agents) > 0 {
			return s.cfg.Agents[0], true
		}
		return config.Agent{}, false
	}
	return s.Get(agentID)
}

// Within 判断 dir 是否等于 root 或位于 root 之下（按路径段比较）
func Within(dir, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(dir))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}
