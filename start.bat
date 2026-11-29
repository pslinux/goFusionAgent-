@echo off
REM ====== Start FusionAgent (default 127.0.0.1:8890) ======
cd /d "%~dp0"
if not exist fusionagent.exe (
  echo fusionagent.exe not found. Run build.bat first.
  exit /b 1
)
fusionagent.exe -config config/config.json -web web/dist
