//go:build !windows && !darwin

package api

import (
	"os"
	"time"
)

// createdTime 在 Linux / 其它平台退回修改时间。
//
// 为什么不用 Stat_t.Ctim：那是「inode 变更时间」（改权限、改属主都会变），
// 与用户心里的「创建时间」不是一回事。用它会得到比 mtime 更晚的时间，
// 排序结果看起来像坏了。Linux 的真创建时间需要 statx() 的 STATX_BTIME，
// 而标准库不暴露；为它引入 x/sys 依赖不值得，宁可在界面上少一列真值。
//
// 前端已知这一点：当 ctime 与 mtime 相等时不额外标注「创建」，
// 避免让用户以为拿到了真值。
func createdTime(fi os.FileInfo) time.Time {
	return fi.ModTime()
}