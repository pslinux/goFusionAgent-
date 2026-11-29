//go:build darwin

package api

import (
	"os"
	"syscall"
	"time"
)

// createdTime 返回文件的创建时间（macOS 的 Stat_t 带 Birthtimespec）。
func createdTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		if t := time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec); !t.IsZero() {
			return t
		}
	}
	return fi.ModTime()
}