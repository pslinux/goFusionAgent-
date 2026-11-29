package agentcore

import "os"

// envAll 返回当前进程环境（os.Environ 的薄封装，便于测试替换）。
func envAll() []string { return os.Environ() }
