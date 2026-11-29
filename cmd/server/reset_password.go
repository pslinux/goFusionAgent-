package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/bcrypt"

	"fusionagent/internal/db"
)

// resetOptions 是 reset-password 的入参（从 flag 收集）。
//
// 为什么把「参数解析」与「实际重置」拆开：原实现整体调用 os.Exit，
// 导致这条**最后自救通道**完全没有测试（矩阵里写了 TestResetPassword*，
// 但函数根本不存在）。拆开之后核心逻辑可以直接断言。
type resetOptions struct {
	User          string
	Password      string
	DataDir       string
	RequireChange bool
	ResetTotp     bool
}

// errResetUsage 表示入参不合法（对应退出码 2）。
type errResetUsage struct{ msg string }

func (e errResetUsage) Error() string { return e.msg }

// resetPassword 执行重置，返回给人看的输出行。
//
// 行为（与命令行语义一致）：
//   - 密码 < 8 位 → 直接拒绝（不能把弱密码写进库）；
//   - 账号不存在 → 报错，不静默创建；
//   - 重置后：密码哈希更新、`disabled` 清零、可选要求下次改密；
//   - 该账号所有登录态失效；
//   - 可选解绑动态码并清空恢复码（否则验证器丢了仍然进不来）。
func resetPassword(d *db.DB, opt resetOptions) ([]string, error) {
	if len(opt.Password) < 8 {
		return nil, errResetUsage{"密码至少 8 位"}
	}
	var id int64
	if err := d.SQL().QueryRow(`SELECT id FROM users WHERE username=?`, opt.User).Scan(&id); err != nil {
		return nil, fmt.Errorf("账号 %q 不存在", opt.User)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(opt.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("生成密码哈希失败：%w", err)
	}
	mustChange := 0
	if opt.RequireChange {
		mustChange = 1
	}
	if _, err := d.SQL().Exec(
		`UPDATE users SET password_hash=?, must_change_password=?, disabled=0 WHERE id=?`,
		string(hash), mustChange, id); err != nil {
		return nil, fmt.Errorf("更新失败：%w", err)
	}
	// 踢掉所有登录态：改密后旧 cookie 必须立刻失效
	if _, err := d.SQL().Exec(
		`UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND revoked_at=''`,
		time.Now().UTC().Format(time.RFC3339), id); err != nil {
		return nil, fmt.Errorf("注销会话失败：%w", err)
	}
	if opt.ResetTotp {
		if _, err := d.SQL().Exec(
			`UPDATE users SET totp_secret='', totp_bound_at='' WHERE id=?`, id); err != nil {
			return nil, fmt.Errorf("解绑动态码失败：%w", err)
		}
		if _, err := d.SQL().Exec(`DELETE FROM recovery_codes WHERE user_id=?`, id); err != nil {
			return nil, fmt.Errorf("清理恢复码失败：%w", err)
		}
	}
	out := []string{
		fmt.Sprintf("✓ 已重置账号 %s 的密码", opt.User),
		fmt.Sprintf("  密码      : %s", opt.Password),
	}
	if opt.RequireChange {
		out = append(out, "  下次登录  : 需先修改密码")
	}
	if opt.ResetTotp {
		out = append(out, "  动态码    : 已解绑（可用新密码直接登录，之后可重新绑定）")
	}
	out = append(out, "  已登出设备: 该账号所有会话已失效")
	return out, nil
}

// runResetPassword 是运维子命令：忘记管理员密码时用它重置。
//
// 用法：
//
//	fusionagent reset-password                 # 重置 admin 为 Admin123 并清标记
//	fusionagent reset-password -user admin -password 'Xxx12345'
//	fusionagent reset-password -data data      # 指定数据目录
//
// 说明：直接操作 SQLite（服务运行中也能改，因为用的是同一份 WAL 库）。
func runResetPassword(args []string) {
	fs := flag.NewFlagSet("reset-password", flag.ExitOnError)
	opt := resetOptions{}
	fs.StringVar(&opt.User, "user", "admin", "要重置的账号")
	fs.StringVar(&opt.Password, "password", "Admin123", "新密码（至少 8 位）")
	fs.StringVar(&opt.DataDir, "data", "data", "数据目录（含 fusionagent.db）")
	fs.BoolVar(&opt.RequireChange, "require-change", true, "重置后要求下次登录改密")
	fs.BoolVar(&opt.ResetTotp, "reset-totp", true, "同时解绑动态码（否则动态码失效时无法登录）")
	_ = fs.Parse(args)

	dbPath := opt.DataDir
	if !filepath.IsAbs(dbPath) {
		if wd, err := os.Getwd(); err == nil {
			dbPath = filepath.Join(wd, dbPath)
		}
	}
	dbPath = filepath.Join(dbPath, "fusionagent.db")
	if _, err := os.Stat(dbPath); err != nil {
		fmt.Fprintf(os.Stderr, "找不到数据库：%s\n", dbPath)
		fmt.Fprintln(os.Stderr, "请用 -data 指定正确目录，或先启动一次面板以创建数据库")
		os.Exit(1)
	}

	d, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "打开数据库失败：%v\n", err)
		os.Exit(1)
	}
	defer d.Close()

	lines, err := resetPassword(d, opt)
	if err != nil {
		if _, ok := err.(errResetUsage); ok {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	fmt.Printf("  数据库    : %s\n", dbPath)
}