package api

import "runtime"

// goVersion 返回运行时版本，用于 /api/version。
func goVersion() string { return runtime.Version() }
