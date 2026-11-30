@echo off
REM ====== FusionAgent 后台启动（独立会话，避免随终端关闭退出）======
REM 为什么需要这个包装脚本：
REM   直接在终端里 Start-Process 起的进程，其控制台会随着发起命令的会话一起结束；
REM   表现为「启动成功、几秒后消失」，而且没有任何错误日志（因为进程是被关闭的，
REM   不是启动失败）。用 schtasks 让任务计划程序托管，进程就不挂在任何终端上。
cd /d "%~dp0.."
"%~dp0..\fusionagent.exe" -config config/config.json -web web/dist >> "%~dp0..\logs\server.out.log" 2>> "%~dp0..\logs\server.err.log"