# _META · 文档工具

只放**文档链路的可执行工具**，不放内部过程记录。

| 工具 | 作用 |
| :--- | :--- |
| `tools/docfp.ps1` | 计算 / 回填 / 校验文档内容指纹 `FP-xxxxxx`（先把正文里的 `FP-` 归一化再算 SHA-256 前 6 位，所以写入指纹不改变指纹本身） |
| `tools/md2html.mjs` | 把 `docs/*.md` 渲染成同名 `.txt` 与 `.html`（三格式同源，避免三份内容漂移） |

## 用法

```powershell
# 校验全部文档指纹（不一致则退出码 1）
powershell -NoProfile -File _META/tools/docfp.ps1 -Check docs/*.md README.md

# 改了文档正文后回填指纹
powershell -NoProfile -File _META/tools/docfp.ps1 docs/需求.md

# 重新生成 txt / html
node _META/tools/md2html.mjs docs/需求.md docs/过程.md docs/部署.md docs/测试.md docs/审计.md docs/总结.md
```

> 约定：`docs/<名>.md` 是唯一源，`.txt` 与 `.html` 由 `md2html.mjs` 生成，不要手改。