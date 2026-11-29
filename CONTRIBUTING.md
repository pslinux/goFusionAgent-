# 贡献指南

感谢你愿意改进 FusionAgent。以下是最小但必要的约定。

## 环境

- Go 1.24+（`go.mod` 按 1.27 声明）
- Node.js 20+
- Windows 10 1809+ / Linux / macOS（需 `/dev/ptmx`）

## 分支与提交

1. Fork 并从 `main` 切出短分支：`feat/xxx`、`fix/xxx`、`docs/xxx`。
2. 一次提交只做一件事，提交信息用 `<type>: <简述>`（`feat` / `fix` / `docs` / `refactor` / `test` / `chore`）。
3. PR 描述写清：**问题现象 → 根因 → 改法 → 怎么验证**。

## 提交前自检

```bash
go build ./...
go vet ./...
go test ./...
cd web && npm test && npm run build && cd ..
```

涉及前端交互的改动，请再跑一次相关 E2E（`web/e2e/*.mjs`，或 `test.bat`）。

## 代码约定

- 注释解释**为什么**，不复述代码在做什么。
- 不引入不必要的新依赖；能进标准库的优先用标准库。
- 对外接口新增字段时，集合类型不得为 `null`（前端会直接 `.forEach`）。
- 修改配置结构时在 `config.Normalize()` 里做向后兼容补齐，不要写迁移脚本。
- 新增对外行为请同步更新 `docs/需求.md` 与 `docs/需求测试对应矩阵.md`。

## 安全

- 不要提交任何 API Key、令牌、内网地址、个人绝对路径；示例配置用 `config/config.example.json`。
- 安全漏洞请按 [SECURITY.md](SECURITY.md) 私下报告，不要开公开 issue。

## License

提交即表示你的贡献以 [MIT](LICENSE) 授权。