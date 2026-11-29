@echo off
REM ====== FusionAgent one-click build (Windows) ======
setlocal
echo [1/3] Download Go modules ...
cd /d "%~dp0"
set GOFLAGS=-mod=mod
go mod download
if errorlevel 1 goto :err

echo [2/3] Build frontend (web -> web/dist) ...
cd /d "%~dp0web"
if not exist node_modules (
  call npm install --no-audit --no-fund
  if errorlevel 1 goto :err
)
call npm run build
if errorlevel 1 goto :err

echo [3/3] Build backend (fusionagent.exe) ...
cd /d "%~dp0"
go build -o fusionagent.exe ./cmd/server
if errorlevel 1 goto :err

echo.
echo Build OK: fusionagent.exe + web/dist
echo Run: fusionagent.exe  (open http://127.0.0.1:8890)
goto :eof

:err
echo Build FAILED. Check the error output above.
exit /b 1
