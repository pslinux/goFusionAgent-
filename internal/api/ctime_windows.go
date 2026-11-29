//go:build windows

package api

import (
	"os"
	"syscall"
	"time"
)

// createdTime 返回文件的**创建时间**（Windows 有真值）。
//
// 为什么值得单独做：Windows 的「创建时间」与「修改时间」经常相差很远
// （复制来的文件创建时间新、内容很旧），文件管理器的「详细信息」视图里
// 这两列是分开的。只给 mtime 会让用户以为「这个文件刚写」。
//
// 取不到时退回 ModTime 而不是零值：零值在界面上会渲染成 1970-01-01，
// 看起来像数据损坏；退回 mtime 至少是「有意义的时间」。
func createdTime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && st != nil {
		// CreationTime 是 FILETIME（自 1601-01-01 起的 100ns 计数），
		// Nanoseconds() 已按该纪元换算，直接喂给 time.Unix 即可。
		if t := time.Unix(0, st.CreationTime.Nanoseconds()); !t.IsZero() {
			return t
		}
	}
	return fi.ModTime()
}