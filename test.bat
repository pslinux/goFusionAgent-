@echo off
REM ====== goFusionAgent one-click test [Windows] ======
REM
REM IMPORTANT: keep this file pure ASCII, and NEVER put a raw ")" inside an
REM   if/else block: cmd.exe treats it as the end of the block, so the rest of
REM   the line becomes a command -- the script dies with "was unexpected at this
REM   time". Two real regressions came from this:
REM     1. UTF-8 Chinese comments broke on code page 936 [mojibake ate quotes]
REM     2. "echo ... [stub] ..." inside the block closed it early
REM   Chinese explanations live in docs/, not in this file.
setlocal
cd /d "%~dp0"
set fail=0

REM Step 0g: no-secrets gate for tracked files (real keys / password hashes /
REM   intranet hosts / personal absolute paths). .gitignore cannot catch a secret
REM   pasted into a file that legitimately belongs in the repo.
echo [0g] no secrets in tracked files
node scripts\check-no-secrets.mjs --all
if errorlevel 1 set fail=1

REM Step 0: static guard for THIS file. These defects only show up when cmd.exe
REM actually parses the script, and a full run takes ~15 minutes -- so check first.
node scripts\check-test-entry.mjs
if errorlevel 1 (
  echo TEST ENTRY INVALID: fix test.bat / test.sh before running.
  exit /b 1
)

REM Doc/impl number consistency: doc claims must match code (agents / tools / goal-audit count)
echo [0b/7] doc numbers consistency
node scripts\doc-numbers.mjs --check
if errorlevel 1 set fail=1

REM Requirement structure: section order / numbering gaps / matrix coverage
REM Captures the 2026-11-22 regression where a global replace ate acceptance 127~137.
echo [0c/7] requirement structure + matrix coverage
node scripts\audit-requirements.mjs --check
if errorlevel 1 set fail=1

REM Self-test of the audit itself: if the checker is broken it would always say PASS.
REM Runs on temp copies, never touches the real docs.
echo [0d/7] audit self-test :: 6 injected defects must all be caught
node scripts\self-test-audit.mjs
if errorlevel 1 set fail=1

REM Prompt-template doc: its "real cases" table must match the requirement doc.
echo [0e/7] prompt template doc facts
node scripts\verify-prompt-doc.mjs
if errorlevel 1 set fail=1

echo [0f/7] vue template refs :: every called helper must exist
node scripts\check-vue-template-refs.mjs
if errorlevel 1 set fail=1

REM Self-test of that gate: it must still catch a real undefined call,
REM after learning to ignore comments and <style> blocks.
echo [0i/7] vue template refs self-test :: 6 injected cases
node scripts\self-test-template-refs.mjs
if errorlevel 1 set fail=1

REM Doc hygiene: duplicate section numbers / control chars / mixed line endings / BOM.
REM Covers the 2026-11-24 findings (deploy 5.6 x2, matrix 9.1 x5, a BEL in the test doc).
echo [0g/7] doc hygiene :: unique section numbers, no control chars, one line-ending style
node scripts\check-doc-hygiene.mjs --check
if errorlevel 1 set fail=1

REM Self-test of the hygiene checker: four injected defects must all be caught.
echo [0h/7] doc hygiene self-test :: 4 injected defects must all be caught
node scripts\self-test-hygiene.mjs
if errorlevel 1 set fail=1

echo [1/7] go vet ./...
go vet ./...
if errorlevel 1 set fail=1

echo [2/7] go test ./... -count=1
go test ./... -count=1
if errorlevel 1 set fail=1

echo [3/7] frontend unit tests :: vitest
cd /d "%~dp0web"
if not exist node_modules (
  call npm install --no-audit --no-fund
)
call npm test
if errorlevel 1 set fail=1

echo [4/7] frontend build
call npm run build
if errorlevel 1 set fail=1

echo [5/7] E2E :: Playwright, needs running server at 127.0.0.1:8890
if "%SKIP_E2E%"=="1" (
  echo skipped [SKIP_E2E=1]
) else (
  call npx playwright install chromium >nul 2>&1
  echo   -- core UI --
  node e2e\run-e2e.mjs
  if errorlevel 1 set fail=1
  echo   -- gateway four protocols :: local stub upstream, no external service --
  node e2e\gateway-stub.mjs
  if errorlevel 1 set fail=1
  node e2e\api-full.mjs
  if errorlevel 1 set fail=1
  node e2e\deep-interaction.mjs
  if errorlevel 1 set fail=1
  node e2e\component-audit.mjs
  if errorlevel 1 set fail=1
  node e2e\terminal-buttons.mjs
  if errorlevel 1 set fail=1
  node e2e\file-preview.mjs
  if errorlevel 1 set fail=1
  node e2e\artifacts-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\preview-v33.mjs
  if errorlevel 1 set fail=1
  node e2e\preview-tree-v361.mjs
  if errorlevel 1 set fail=1
  node e2e\allowall-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\permissions.mjs
  if errorlevel 1 set fail=1
  echo   -- workspace / tree / picker --
  node e2e\tree-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\tree-v36.mjs
  if errorlevel 1 set fail=1
  REM Column layout + sorting (v4.1.2): measures real gaps instead of eyeballing,
  REM because scoped-CSS regressions look fine in a screenshot of one row.
  node e2e\tree-columns.mjs
  if errorlevel 1 set fail=1
  REM Preview font size (v4.1.4): measures computed font-size of body + every heading level.
  node e2e\preview-fontsize.mjs
  if errorlevel 1 set fail=1
  REM Icon consistency (v4.1.5): walks every view and asserts no colored emoji remains.
  node e2e\icons-consistency.mjs
  if errorlevel 1 set fail=1
  REM Folder picker Miller layout (v4.1.6): structure + navigation + dirs-only.
  node e2e\folder-picker-miller.mjs
  if errorlevel 1 set fail=1
  REM Terminal path links (v4.1.3): prints a real path into the buffer, clicks it,
  REM then asserts the open-mode menu (dock / float / external) appears.
  node e2e\terminal-paths.mjs
  if errorlevel 1 set fail=1
  node e2e\workspace-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\folder-picker-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\mkdir-api.mjs
  if errorlevel 1 set fail=1
  echo   -- v2 API / UI --
  node e2e\agent-config-api.mjs
  if errorlevel 1 set fail=1
  node e2e\v2-api.mjs
  if errorlevel 1 set fail=1
  node e2e\v2-ui.mjs
  if errorlevel 1 set fail=1
  echo   -- repair: temporarily rewrites an agent config, then restores --
  node e2e\repair-e2e.mjs
  if errorlevel 1 set fail=1
  echo   -- security: TOTP / recovery codes / users / password gate / devices --
  node e2e\security-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\security-ui.mjs
  if errorlevel 1 set fail=1
  node e2e\antigravity-suite.mjs
  if errorlevel 1 set fail=1
  echo   -- repair agent: repairAgentId independent of defaultAgentId --
  node e2e\repair-agent-suite.mjs
  if errorlevel 1 set fail=1
  echo   -- audit rotation + session turns + reconnect --
  node e2e\session-audit-suite.mjs
  if errorlevel 1 set fail=1
  node e2e\session-turns-live.mjs
  if errorlevel 1 set fail=1
  echo   -- login required + default password + forced change gate --
  node e2e\login-required.mjs
  if errorlevel 1 set fail=1
  node e2e\login-ui.mjs
  if errorlevel 1 set fail=1
  echo   -- brand title goFusionAgent --
  node e2e\brand-title-suite.mjs
  if errorlevel 1 set fail=1
  echo   -- v2.4 user-reported issues: tree-up / TOTP QR / no config pollution --
  node e2e\user-issues-suite.mjs
  if errorlevel 1 set fail=1
  echo   -- bind: direct vs inherited binding shown distinctly --
  node e2e\bind-inherit-ui.mjs
  if errorlevel 1 set fail=1
  echo   -- antigravity without Google login :: gemini CLI via gateway --
  node e2e\antigravity-noauth.mjs
  if errorlevel 1 set fail=1
  echo   -- built-in agent chat :: web session, approval, tools, sessions --
  node e2e\agent-chat-live.mjs
  if errorlevel 1 set fail=1
  node e2e\agent-chat-ui.mjs
  if errorlevel 1 set fail=1
  echo   -- session delete + keepalive prompt injection --
  node e2e\session-delete-keepalive.mjs
  if errorlevel 1 set fail=1
  echo   -- prompt rules / terminal fullscreen / tools panel / skill import --
  node e2e\v271-features.mjs
  if errorlevel 1 set fail=1
  echo   -- terminal preview / workspace tree / rules-on-agent / inspector --
  node e2e\v28-features.mjs
  if errorlevel 1 set fail=1
  echo   -- a11y / resilience / dedupe --
  node e2e\a11y-audit.mjs
  if errorlevel 1 set fail=1
  node e2e\resilience-live.mjs
  if errorlevel 1 set fail=1
  node e2e\dedupe-live.mjs
  if errorlevel 1 set fail=1
  echo   -- requirement / contract self-check --
  node scripts\verify-features.mjs
  if errorlevel 1 set fail=1
  node scripts\contract-audit.mjs
  if errorlevel 1 set fail=1
  echo   -- requirement audit: R1-R13 plus UI --
  node e2e\goal-audit.mjs
  if errorlevel 1 set fail=1
  echo   -- v4.0.0 step checklist :: steps event / UI contract / -r resume --
  node e2e\v4-steps.mjs
  if errorlevel 1 set fail=1
  echo   -- real CLI through panel gateway :: local stub upstream, no external service --
  if "%SKIP_CLI_STUB%"=="1" (
    echo   skipped agent-live-stub [SKIP_CLI_STUB=1]
  ) else (
    node e2e\agent-live-stub.mjs
    if errorlevel 1 set fail=1
  )
  echo   -- real upstream connectivity :: needs a working provider, RUN_AGENT_E2E=1 --
  if "%RUN_AGENT_E2E%"=="1" (
    node e2e\agent-runtime.mjs
    if errorlevel 1 set fail=1
  ) else (
    echo   skipped agent-runtime :: set RUN_AGENT_E2E=1 to enable
  )
)

cd /d "%~dp0"
if "%fail%"=="1" (
  echo.
  echo TEST FAILED.
  exit /b 1
)
echo.
echo All tests passed: backend + frontend unit + E2E.
REM Always set the exit code explicitly.
REM   `goto :eof` returns whatever ERRORLEVEL happens to be left over from the
REM   last command, so a fully green run could still exit 1 (and a CI job would
REM   report failure while the log says "All tests passed" -- the worst kind of
REM   contradiction). State the result instead of inheriting it.
exit /b 0