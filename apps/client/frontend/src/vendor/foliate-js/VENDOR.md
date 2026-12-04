# foliate-js（vendored，固定 commit）

## 为什么 vendor 而不是装 npm 包

npm 上的 `foliate-js` 是**第三方冒名包**，不是上游作者的仓库（见 docs/research/50-vue3-reader-stack.md §2.1 / §5.7）。
上游 README 自己就写着「Expect it to break and the API to change at any time. Use it at your own risk.」
并建议以 git submodule 方式引入。因此这里直接把上游源码拷进仓库并固定 commit。

## 固定版本

| 项 | 值 |
|---|---|
| 仓库 | https://github.com/johnfactotum/foliate-js |
| **commit** | **`78914aef4466eb960965702401634c2cb348e9b1`** |
| commit 标题 | Use original hrefs for external links and add isExternal in fb2.js (#129) |
| commit 时间 | 2026-05-01 19:24:25 +0000 |
| 获取方式 | `git clone --depth 1` 后删除 `.git`（本目录已无 git 元数据） |
| 许可 | MIT（见同目录 `LICENSE`） |

## 怎么补/怎么升级

```powershell
# 重新拉取（升级时用；注意先确认新 commit 的 API 变化）
cd apps/client/frontend/src/vendor
Remove-Item -Recurse -Force foliate-js
git clone --depth 1 https://github.com/johnfactotum/foliate-js foliate-js
cd foliate-js
git rev-parse HEAD          # ← 把这个值更新到上面的表格
Remove-Item -Recurse -Force .git

# ★ 升级后必须重新镜像 pdfjs 运行时资产（见下方「pdfjs 运行时资产镜像」）
cd apps/client/frontend
$v = 'src/vendor/foliate-js/vendor/pdfjs'; $d = 'public/pdfjs'
Remove-Item -Recurse -Force $d; New-Item -ItemType Directory -Path $d -Force | Out-Null
Copy-Item "$v/pdf.worker.mjs", "$v/text_layer_builder.css", "$v/annotation_layer_builder.css" $d
Copy-Item -Recurse "$v/cmaps" "$d/cmaps"; Copy-Item -Recurse "$v/standard_fonts" "$d/standard_fonts"
```

## 对上游的改动（PDF 集成补丁）

| 文件 | 改动 | 原因 |
|---|---|---|
| `pdf.js:1` | `pdfjsPath` 从 `new URL(\`vendor/pdfjs/${path}\`, import.meta.url)` 改为根路径 `/pdfjs/${path}` | Rolldown 会把 `new URL(模板, import.meta.url)` 重写成运行时 `import.meta.glob(...)` 原样调用（非浏览器 API，prod 打开 PDF 即抛错），且不会把 pdfjs 运行时资产 emit 出来。改成根路径后，dev / 打包 exe 都从 `public/pdfjs/` 镜像加载同一份资产。 |

### pdfjs 运行时资产镜像

`pdf.js` 在**运行时**按 URL 加载这些资源（worker / cmaps / standard_fonts / CSS），
Vite 不会把它们作为模块资产 emit，所以把它们**镜像**到 `public/pdfjs/`（构建时原样拷进
`dist/pdfjs/`，随 `//go:embed all:frontend/dist` 被打进 exe）：

| 资产 | 体积 | 说明 |
|---|---|---|
| `pdf.worker.mjs` | 2.2 MB | pdfjs worker；Go 侧按 `.mjs` 映射 `text/javascript`，可正常加载 |
| `cmaps/` | 1.4 MB（169 个 `.bcmap`） | 未内嵌字体的 CJK/Type0 PDF 需要它才能正确取字 |
| `standard_fonts/` | 0.8 MB | 标准 14 字体（Foxit + Liberation） |
| `text_layer_builder.css` / `annotation_layer_builder.css` | 16 KB | pdf.js 顶层 `fetch` 内嵌到渲染页 |

镜像来源即 `vendor/pdfjs/`（上游随仓库自带的 pdfjs-dist）。**升级 foliate-js 后必须重跑上方
「怎么补/怎么升级」里的镜像命令**，否则 `public/pdfjs/` 与 vendored 版本不一致。

## 已解决的 Vite 兼容问题（历史）

曾经（接入 PDF 之前）构建会打印：

```
[plugin builtin:vite-import-glob] Invalid glob pattern: `vendor/pdfjs/*` in file 'src/vendor/foliate-js/pdf.js'
```

根因是上游 `pdf.js:1` 的 `new URL(\`vendor/pdfjs/${path}\`, import.meta.url)` 被 Rolldown
识别为 glob 项：既没有正确 emit 资产，又会在产物里留下 `import.meta.glob(...)` 运行时调用，
导致 **PDF 在打包 exe 里必然打不开**（`import.meta.glob is not a function`）。
现已被上表「对上游的改动」根治，构建不再打印该警告，PDF 运行时资产从 `public/pdfjs/` 加载。

## 我们依赖的上游事实（改动时要重新核对）

| 事实 | 位置 | 我们怎么用 |
|---|---|---|
| `foliate-view` 是 custom element，closed shadow root | `view.js` `#root = this.attachShadow({mode:'closed'})` | 实例绝不进 ref/reactive；样式只能靠 `::part()` |
| 章节文档只能通过 `#iframe.contentDocument` 拿到 | `paginator.js` | 这是 Arch-A（opaque 帧）判死的原因（ADR-003 §9.1） |
| **不注入任何脚本** | `paginator.js` 全文无 `<script>` | L2 的 `script-src 'none'` 不会破坏分页（ADR-003 §9.2） |
| `transformTarget` 的 `data` 事件是唯一早于解析的变换点 | `epub.js` `Loader.createURL` | L2 净化的接入点，见 `src/reader/sanitize.ts` |
| `renderer.setStyles(string \| [before, style])` | `paginator.js` `setStyles` | 主题双写的第二节 |
| 高亮外观走 `--overlayer-highlight-opacity` / `-blend-mode` | `overlayer.js` | 主题变量里已定义 |

## 已删除/未纳入的内容

- `.git`（已删除，避免和主仓库的 git 索引冲突）
- `vendor/pdfjs/*.map`（source map，约 7.6 MB）**保留**，但注意它们会让仓库体积明显变大；
  如果之后要瘦身，删掉 `*.map` 是安全的（不影响运行）。
- `node_modules` 相关的构建产物（上游无构建步骤，源码即产物）。
