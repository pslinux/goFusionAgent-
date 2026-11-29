package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"fusionagent/internal/agents"
	"fusionagent/internal/api"
	"fusionagent/internal/db"
	"fusionagent/internal/gateway"
	"fusionagent/internal/store"
	"fusionagent/internal/terminal"
)

func main() {
	// `fusionagent agent ...` 走内置自研 Agent（等价于面板里的 fusion Agent）
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent":
			runAgentCommand(os.Args[2:])
			return
		case "models", "model":
			runModelsCommand(os.Args[2:])
			return
		case "agents":
			runAgentsCommand(os.Args[2:])
			return
		case "sessions":
			runSessionsCommand(os.Args[2:])
			return
		case "skills":
			runSkillsCommand()
			return
		case "mcp":
			runMCPCommandV2(os.Args[2:])
			return
		case "plugin", "plugins":
			runPluginCommand(os.Args[2:])
			return
		case "changelog":
			runChangelogCommand()
			return
		case "config":
			runConfigCommand(os.Args[2:])
			return
		case "reset-password", "resetpw":
			runResetPassword(os.Args[2:])
			return
		case "version", "--version", "-v":
			fmt.Println(versionString())
			return
		case "help", "--help", "-h":
			fmt.Println(usage())
			return
		}
	}

	var cfgPath string
	var webDist string
	var noDB bool
	flag.StringVar(&cfgPath, "config", "config/config.json", "配置文件路径")
	flag.StringVar(&webDist, "web", "web/dist", "前端静态资源目录")
	flag.BoolVar(&noDB, "no-db", false, "禁用 SQLite（审计/会话/登录将不可用）")
	flag.Parse()

	st, err := store.New(cfgPath)
	if err != nil {
		log.Fatalf("初始化配置存储失败: %v", err)
	}

	cfg := st.Get()
	cfg.Gateway.LocalURL = deriveLocalURL(cfg.Listen, cfg.Gateway.LocalURL)

	// SQLite：审计日志、终端会话、登录态、Agent 版本记录
	var database *db.DB
	if !noDB {
		dbPath := cfg.DataDir
		if dbPath == "" {
			dbPath = "data"
		}
		if !filepath.IsAbs(dbPath) {
			if wd, e := os.Getwd(); e == nil {
				dbPath = filepath.Join(wd, dbPath)
			}
		}
		dbPath = filepath.Join(dbPath, "fusionagent.db")
		database, err = db.Open(dbPath)
		if err != nil {
			log.Printf("警告：SQLite 打开失败（审计/会话/登录不可用）: %v", err)
		} else {
			log.Printf("SQLite 已就绪: %s (schema v%d)", dbPath, database.SchemaVersion())
		}
	}

	ag := agents.New(cfg)
	gw := gateway.New(cfg)
	terms := terminal.NewManager(cfg.Shell)
	defer terms.CloseAll()

	srv := api.New(st, ag, gw, terms, database)
	if database != nil {
		if u, p := srv.EnsureAdmin(); u != "" {
			log.Printf("========== 初始管理员账号 ==========")
			log.Printf("  用户名: %s", u)
			log.Printf("  密码  : %s", p)
			log.Printf("  首次登录后会要求先修改密码。")
			log.Printf("===================================")
		}
		// 已存在账号时也提示当前是否需要登录，避免用户不知道默认密码
		ac := st.Get().Auth
		if ac.Enabled {
			log.Printf("登录已启用：请访问面板并用管理员账号登录（默认 admin / %s，改过则用新密码）",
				api.DefaultAdminPassword)
			if ac.LocalBypass {
				log.Printf("提示：当前开启了「本机回环免登录」，本机访问不需要登录")
			}
		}
	}

	mux := http.NewServeMux()
	srv.Routes(mux, webDist)

	// 中间件顺序（从外到内）：安全头 → panic 恢复 → 请求日志 → 登录校验 → 强制改密
	var handler http.Handler = mux
	handler = srv.ChangePasswordGate(handler)
	handler = srv.AuthMiddleware(handler)
	handler = srv.RequestLogMiddleware(handler)
	handler = api.RecoverMiddleware(handler)
	handler = api.SecurityHeaders(handler)

	addr := cfg.Listen
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       0, // 终端 WebSocket / SSE 需要长连接，不设整体超时
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("goFusionAgent v%s 已启动，监听 %s (前端目录: %s)", api.Version, addr, webDist)
		log.Printf("统一模型网关入口: http://127.0.0.1%s/v1", portOf(addr))
		log.Printf("就绪检查: http://127.0.0.1%s/api/ready", portOf(addr))
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("服务启动失败: %v", err)
		}
	}()

	// 优雅退出：关闭所有终端子进程，避免残留 Agent 进程
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Println("收到退出信号，正在关闭终端会话…")
	terms.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	if database != nil {
		_ = database.Close()
	}
	log.Println("已退出")
}

// portOf 把 ":8890" 转成 ":8890"（便于拼接提示 URL）
func portOf(addr string) string {
	if addr == "" {
		return ":8890"
	}
	if addr[0] == ':' {
		return addr
	}
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[i:]
		}
	}
	return addr
}

// deriveLocalURL 在用户未自定义本地网关地址时，让它跟随实际监听端口
func deriveLocalURL(listen, current string) string {
	const defaultURL = "http://127.0.0.1:8890"
	if current != "" && current != defaultURL {
		return current
	}
	port := strings.TrimPrefix(portOf(listen), ":")
	if port == "" {
		port = "8890"
	}
	return "http://127.0.0.1:" + port
}
