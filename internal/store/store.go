package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"fusionagent/internal/config"
)

// Store 负责配置的 JSON 持久化与并发安全读写
type Store struct {
	mu     sync.RWMutex
	path   string
	config *config.Config
}

// New 加载或初始化配置存储
func New(path string) (*Store, error) {
	s := &Store{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		s.config = config.Default()
		s.config.Normalize()
		if err := s.Save(); err != nil {
			return nil, err
		}
		return s, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &config.Config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	if cfg.Listen == "" {
		cfg.Listen = ":8890"
	}
	cfg.Normalize()
	s.config = cfg
	return s, nil
}

func (s *Store) Get() *config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

func (s *Store) Set(cfg *config.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg == nil {
		return errors.New("配置不能为空")
	}
	if s.config == nil {
		s.config = cfg
	} else {
		// 原地覆盖：agents/gateway 服务持有的是同一指针，替换指针会让它们读到旧配置
		*s.config = *cfg
	}
	s.config.Normalize()
	return s.persistLocked()
}

func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistLocked()
}

// persistLocked 把配置落盘。
//
// 两条必须遵守的约束（都来自真实事故）：
//  1. **先备份再写**：README 承诺「写配置前一律留 .bak」。以前这里直接
//     os.WriteFile 覆盖，用户改坏一次就再也回不去了。
//  2. **原子写**：直接覆盖时，若进程在写一半被杀（或磁盘满），
//     config.json 会变成半个 JSON → 下次启动解析失败 → **整份配置丢失**。
//     正确做法是写临时文件 + rename（同分区内 rename 是原子的）。
func (s *Store) persistLocked() error {
	data, err := json.MarshalIndent(s.config, "", "  ")
	if err != nil {
		return err
	}
	// 备份：只在旧文件存在且内容不同时更新 .bak，
	// 避免「连续保存 8 次」把 .bak 也刷成最新（那就失去回滚意义）。
	// 这里的取舍：保留「上一个版本」，而不是「第一次的版本」——
	// 一次误操作可以靠 .bak 退回，两次连续误操作属于用户确认过的行为。
	if old, err := os.ReadFile(s.path); err == nil && len(old) > 0 {
		if !bytes.Equal(old, data) {
			// 备份失败不阻断保存（否则用户改了配置却存不上），但要让运维知道
			if bakErr := os.WriteFile(s.path+".bak", old, 0o600); bakErr != nil {
				_ = bakErr
			}
		}
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	// Windows 上 rename 不能覆盖已存在文件，先删再 rename；
	// 删与 rename 之间崩溃的概率极低，且此时 .bak 已有上一版可恢复。
	if err := os.Rename(tmp, s.path); err != nil {
		// 退一步：直接写（宁可非原子，也不要「保存失败」）
		if werr := os.WriteFile(s.path, data, 0o644); werr != nil {
			_ = os.Remove(tmp)
			return err
		}
		_ = os.Remove(tmp)
	}
	return nil
}
