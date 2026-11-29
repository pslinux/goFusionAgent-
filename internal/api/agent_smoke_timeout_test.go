package api

import (
	"runtime"
	"testing"
	"time"

	"fusionagent/internal/config"
)

// 超时必须按时返回 —— 这条断言在 2026-11-28 之前是「假绿」的：
// runAgentSmoke 用 CommandContext + CombinedOutput 时，Windows 上 `cmd /c`
// 被杀而 node 孙进程活着并持有 stdout 管道，于是 CombinedOutput 一直等 EOF，
// 120 秒超时形同虚设（实测卡满 4 分半，repair-e2e 因此稳定红）。
//
// 修法：WaitDelay 兜底 + 看门狗 taskkill /T 杀整棵树。
// 本测试用「父进程立刻退出、孙进程继续占着管道」复刻该场景。
func TestRunAgentSmokeTimesOutPromptly(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过（真实起进程）")
	}

	var line string
	if runtime.GOOS == "windows" {
		// `cmd /c ping -n 60` 复刻真实场景：cmd.exe 只是外壳，ping.exe 才是那个
		// 持续往管道写数据的子进程。CommandContext 只杀 cmd.exe，
		// ping.exe 会活下来继续持有 stdout → 修复前 Wait 要等满 60 秒。
		line = `ping -n 60 127.0.0.1`
	} else {
		line = `sleep 60`
	}

	timeout := 1500 * time.Millisecond
	start := time.Now()
	_, _, timedOut := runAgentSmoke(nil, config.Agent{}, line, timeout)
	elapsed := time.Since(start)

	if !timedOut {
		t.Fatalf("应识别为超时（elapsed=%s）", elapsed)
	}
	// 允许 timeout + WaitDelay(5s) + 调度抖动；关键是「远小于 60 秒」。
	// 修复前这里是 60s+（被孙进程拖住），修复后约 1.5s。
	if elapsed > timeout+7*time.Second {
		t.Fatalf("超时后返回过慢：%s（应约 %s，最多再加 WaitDelay 5s）", elapsed, timeout)
	}
}

// 命令正常退出时不得被判超时（避免把「跑完但报错」误判成超时降级 skip）。
func TestRunAgentSmokeNormalExitNotTimeout(t *testing.T) {
	line := "exit 1"
	if runtime.GOOS == "windows" {
		line = "exit /b 1"
	}
	_, err, timedOut := runAgentSmoke(nil, config.Agent{}, line, 10*time.Second)
	if timedOut {
		t.Fatal("正常退出（哪怕非 0 退出码）不应判超时")
	}
	if err == nil {
		t.Fatal("exit 1 应返回 err")
	}
}