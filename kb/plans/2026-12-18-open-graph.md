---
created: 2026-12-18
tags:
  - open-graph
  - og-image
  - telegram
  - html
  - server
---

# 优化 Open Graph 元数据与默认预览图

## PRD

### 背景

把 tinyhost 上发布的公开 App 链接或临时预览链接发到 Telegram、Discord、Slack、X 等聊天和社交工具时，经常看不到预览图，或有时能抓到缩略图、有时只剩纯文字链接，表现很不稳定。

调研现有实现后，发现造成这一现象有五个叠加原因：

1. **`robots.txt` 一刀切禁止所有爬虫**：服务端的 `/robots.txt` 目前返回 `User-agent: *` / `Disallow: /`。阻止搜索引擎收录的职责本来已经由 `X-Robots-Tag: noindex` 承担，但 `robots.txt` 的全量禁止会拦住遵守 `robots.txt` 的社交预览爬虫（`TelegramBot`、`Twitterbot`、`Slackbot`、`Discordbot` 等）。
2. **托管的 HTML 没有默认 OG 元数据和默认预览图**：服务端按原始字节直出静态 HTML。Agent 生成的报表、图表、交互工具页面大多没有 `og:*` / `twitter:*` 标签，正文往往是 Canvas/SVG/JS 渲染也没有足够大的 `<img>`，Telegram 只能启发式瞎猜，结果时有时无。连 tinyhost 自己的首页也缺少 OG 标签，只有 SVG 图标（Telegram 不渲染 SVG 预览图）。
3. **HTML 里写了相对路径的 `og:image` 会失效**：tinyhost 要求 App 内所有资源都使用相对路径（如 `./cover.png`），以便同一份包在主入口、版本地址、App 预览、临时预览和改名后都能共用。但 Open Graph 协议与 Telegram/X/Discord 要求 `og:image` 和 `og:url` 必须是带完整协议与域名的绝对地址，相对路径在不同平台下表现不稳定甚至直接丢图。
4. **缺少尺寸声明与大图卡片标记**：缺少 `og:image:width`、`og:image:height`、`og:image:type` 和 `twitter:card`（`summary_large_image`）时，Telegram 首次分享经常在探测图片前放弃出图，或退化成右侧小方图。
5. **单文件 HTML 把 `<head>` 撑得很大**：Agent 生成的单文件页面常在 `<head>` 里内联大量 CSS/JS；如果 OG 标签放在 `</head>` 前，只读文档前几十或几百 KB 的预览爬虫可能读不到。

### 目标

让 tinyhost 上所有公开页面（公开 App 主入口、固定版本、App 预览、临时预览以及服务首页）分享到 Telegram 等平台时，都能稳定展示完整、清晰的社交预览卡片与预览图；同时严格尊重 HTML 自身已经声明的 Open Graph / Twitter Card 信息，绝不用默认设置覆盖页面原有的 OG 标签。

### 功能与交互

**1. 放行社交预览爬虫，同时保持不被搜索引擎收录**

- `/robots.txt` 对常见社交预览爬虫（Telegram、Twitter/X、Discord、Slack、Facebook、WhatsApp、LinkedIn、Apple 等）放行页面和预览图抓取，但仍禁止访问 API 路径；对其他通用爬虫维持全站禁止。
- 所有响应继续保留 `X-Robots-Tag: noindex`，不改变「不做搜索引擎收录」的约束。

**2. 严格保留 HTML 自身的 OG 信息，仅补齐缺失项**

对于状态码为 200 的公开 HTML 文档：

- **不覆盖已有声明**：如果 HTML 的 `<head>` 里已经写了 `og:title`、`og:description`、`og:image`、`og:url`、`og:type`、`og:site_name`、`twitter:card`、`twitter:image` 等（无论用 `property` 还是 `name` 属性，不区分大小写，只要 `content` 非空），一律保留原值，不用默认设置覆盖。
- **HTML 已有自定义图片时不替换为默认图**：只要 HTML 已提供 `og:image`（含 `og:image:url`、`og:image:secure_url`）或 `twitter:image`（含 `twitter:image:src`），就不注入 tinyhost 的默认预览图。如果 HTML 只写了 `twitter:image` 而没写 `og:image`，把该图片补成 `og:image`，让 Telegram 也能显示作者指定的图片。
- **自动把相对路径补全为绝对地址**：如果 HTML 自己的 `og:image`、`og:image:url`、`og:image:secure_url`、`twitter:image`、`twitter:image:src` 或 `og:url` 写的是相对路径（如 `./og.png`、`assets/cover.jpg`）或协议相对路径（`//cdn.example.com/a.png`），在输出时按当前访问的完整页面地址转成绝对 `http(s)://` 地址；已经是完整绝对地址的原样保留。
- **本地图片自动补齐尺寸与类型**：如果 HTML 仅声明了一张 `og:image` 且解析后落在当前版本的本地文件里（PNG/JPEG/GIF/WebP），且 HTML 没写 `og:image:width` / `height` / `type`，则自动读取该图片头信息并在该 `og:image` 标签紧后面补齐缺失的尺寸和 MIME 类型；如果已写则不覆盖。
- **补齐缺失的默认元数据**：对 HTML 缺失的字段按以下优先级补齐，并插在 `<head>` 靠前位置（紧跟字符集声明之后），避免被大段内联样式或脚本挤出爬虫读取范围：
  - `og:title`：`twitter:title` → HTML `<title>` → 版本 manifest 标题 → App 标题 → App slug（临时预览回退为 `tinyhost preview`，绝不暴露 Agent 本地路径）
  - `og:description`：`twitter:description` → HTML `<meta name="description">` → 简洁的页面地址兜底文案
  - `og:url`：当前规范绝对地址（去掉无关查询参数）
  - `og:type`：`website`
  - `og:site_name`：`tinyhost`
  - `og:image`：tinyhost 生成的 1200×630 PNG 预览图绝对地址，并紧随其后补齐 `og:image:width`（`1200`）、`og:image:height`（`630`）、`og:image:type`（`image/png`）
  - `twitter:card`：`summary_large_image`（仅在页面有图或补了默认图、且 HTML 未自定义 `twitter:card` 时补齐）
  - `twitter:image`：与最终 `og:image` 一致（仅在 HTML 未自定义 `twitter:image` / `twitter:image:src` 时补齐）
- **原文件不可变**：所有补齐与相对地址补全都在 HTTP 访问时实时完成，不修改已存储的原始文件内容；通过 CLI 或后台下载版本时拿到的仍是完全未改动过的原文件。非完整 HTML 文档（如纯文本或无 `<head>`/`<html><body>` 结构的 HTML 片段）以及非 200 响应（如 404 页）不做改动。

**3. 自动生成默认 PNG 预览图**

- 为没有自定义预览图的公开页面和服务首页，动态生成一张 **1200×630 的浅色 PNG 预览卡片**，沿用 tinyhost 的视觉风格（暖灰纸感底色、白色卡片、品牌标识、页面标题、可选摘要、底部等宽页面路径与版本/预览标记）。
- 支持中英文混合排版与自动换行/省略，遇到字体不支持的字符（如冷门字或 emoji）安全跳过或回退到 ASCII slug，不出现乱码方块。
- 图片地址带内容摘要：标题、摘要或页面路径变化后地址自动变化，避免聊天软件或缓存长期卡在旧图；同内容命中缓存直接返回，响应快、体积小（通常几十 KB）。
- 图片生成作为独立模块设计，预留模板字段与接口，便于后续接入「App 详情页预览图区域与多套模板切换」。

**4. 服务首页与权限边界**

- 服务首页（`/`）本身也补齐完整的 OG 与 Twitter Card 元数据，指向专属默认预览图。
- **私有 App 严格保密**：私有 App（及其预览）在未登录时继续拦截并返回原跳转/401，其默认预览图地址在未登录时同样拒绝访问，绝不向外部爬虫泄露私有 App 的标题、描述或预览图。已删除（回收站）的 App 和已过期的预览，对应的预览图地址也立即失效。

### 不做的事

- 后台 App 详情页的「社交链接预览图」UI 展示区与多套预览图模板切换（已在 `kb/todo.md` 另列，留待下一阶段接入本模块）。
- CLI 新增模板/封面图参数，或扩展 `tinyhost.json` 的新字段。
- 使用无头浏览器对网页做真实渲染截图（违背单二进制无 CGO 的轻量定位）。
- 为私有 App 生成免登录的公开预览卡片。
- 数据库 schema 变更与迁移。

### 验收标准

1. 请求 `/robots.txt` 返回 200，`TelegramBot`、`Twitterbot`、`Discordbot`、`Slackbot` 等预览爬虫被 `Allow: /` 放行且禁止 `/_/api/`，同时保留 `User-agent: *` 的 `Disallow: /`；响应头仍保持 `X-Robots-Tag: noindex`。
2. 发布一个不含任何 `og:*` 标签的公开 HTML 页面（含中文标题和摘要）：访问其 HTML 能在 `<head>` 靠前位置读到完整的 `og:title`、`og:description`、`og:url`、`og:type`、`og:site_name`、`og:image`（绝对 URL）、`og:image:width=1200`、`og:image:height=630`、`og:image:type=image/png`、`twitter:card=summary_large_image`；访问 `og:image` 地址返回 `200`、`image/png`、1200×630 的有效 PNG 图片，且正常渲染中文与英文。
3. 发布一个已包含完整 `og:*` / `twitter:*`（绝对 URL）的公开 HTML 页面：访问返回的 HTML 保留原有全部标签，没有任何字段被默认值覆盖。
4. 发布一个只包含部分 OG 标签的页面（如只有 `og:title` 无 `og:image`，或只有 `og:image` 无 `og:title`，或用 `name="og:image"`，或只有 `twitter:image`，或显式写了 `twitter:card=summary`）：已有标签均不被覆盖，仅补齐缺失字段；有 `og:image` 或 `twitter:image` 时绝不注入 tinyhost 默认预览图。
5. 发布一个使用相对路径 `og:image`（如 `./cover.png`）的公开页面：在 `/<slug>/`、`/<slug>@v1/`、`/<slug>@<hash>/`、`/_p/<token>/` 访问时，`og:image` 都被补全为对应前缀下的完整绝对 URL；当 `cover.png` 存在于当前版本时，紧跟该 `og:image` 标签后自动补齐缺失的 `og:image:width`/`height`/`type`。
6. 服务首页 `/` 包含完整的 OG 与 Twitter Card 标签，其 `og:image` 返回有效的 1200×630 PNG 预览图。
7. 私有 App 在未登录状态下，访问页面和访问其默认预览图地址均被拒绝，不泄露标题或任何内容；回收站 App 返回 404，已过期的临时预览/App 预览返回 410；临时预览的 OG 信息绝不泄露 Agent 本地路径 `source`。
8. 存储的原始 HTML 不被改写：`tinyhost pull` 与后台下载 zip 拿到的仍是上传时的原始字节；无 `<head>` / `<html><body>` 结构的简单片段（以及 404 页、非 HTML 资源）原样输出，不破坏现有 `ETag`、`If-None-Match`、`HEAD`、`Range` 行为。
9. 使用 `curl -A "TelegramBot (like TwitterBot)"` 本地实机验证上述场景，并肉眼检查生成的中文/英文/首页 PNG 预览卡片无错位、无截断异常、无乱码方块。

---

## Tech Design

### 方案

新增独立的 `internal/og` 包承担两件事：**HTML `<head>` 级流式元数据解析/非覆盖补齐**，以及**纯 Go 1200×630 PNG 卡片渲染（带内存 LRU 缓存与模板抽象）**。服务端在 `content.go` 返回状态 200 的 `text/html` 时，仅读取前 256 KiB 做 `<head>` 扫描与字节偏移修补，正文剩余部分继续直接从 blob 文件流式拼接输出；同时在 apps 域名下挂载只读的 `/_/og/` 端点按真实存储数据按需生成并缓存 PNG 预览图。

关键决策：

| 决策 | 理由 | 否决的备选 |
|---|---|---|
| 所有请求统一返回补齐后的 HTML，不做 User-Agent 分流 | Telegram、iMessage、微信、飞书、Notion、Arc 等抓取器 UA 五花八门且常伪装成普通浏览器；按 UA 分流会漏抓并制造「有时出图有时不出」的新不稳定，还会引入 `Vary: User-Agent` 缓存分裂。统一输出对浏览器零副作用，且 `curl` 所见即爬虫所见 | 仅对已知 Bot UA 注入 OG：维护 UA 列表脆弱，本地排查困难，易被视为 cloaking |
| 使用 `golang.org/x/net/html` tokenizer + 字节偏移修补，而非正则或 DOM 重序列化 | tokenizer 精确跳过 `<!-- -->`、`<script>`、`<style>`、`<template>`，正确处理引号/大小写/实体；只修补 `<head>` 内少量字节偏移，正文与原有标签 100% 字节保真；配合 256 KiB 前缀读取 + 拼接 `io.ReadSeeker`，50 MB HTML 也不整文件进内存 | 正则匹配：容易误伤注释和内联脚本中的假标签；`html.Parse` + `html.Render`：会改写整份文档格式且必须全量读入内存 |
| 注入标签放在 `<head>` 顶部（紧跟 `<meta charset>` 之后），而非 `</head>` 前；但本地用户图的 `og:image:width`/`height`/`type` 插在原 `og:image` 标签紧后面 | Agent 生成的单文件 HTML 常在 `<head>` 内联数百 KB 的 CSS/JS，放顶部可确保任何字节截断上限的爬虫都能先读到 OG 标签，同时保住 HTML5 要求 charset 在前 1024 字节内的规则；按 OG 协议，structured property 必须紧跟对应的 `og:image` | 全部插在 `</head>` 前：遇到大内联样式会被爬虫截断；全部放顶部：会让用户已有 `og:image` 的尺寸属性出现在 `og:image` 之前而被忽略 |
| 默认 OG 图采用服务端按路径查库实时生成 + 摘要缓存（`/_/og/c/<digest>/<segment>/<path>.png` 等），不接受外部 query 文本参数 | 绝不允许匿名用户通过 query 伪造任意文字卡片（防钓鱼与 CPU DoS）；且权限校验与内容访问同源——App 改私有、进回收站或预览过期后，预览图立即失效；LRU 缓存按服务端算出的 `card.Digest()` 建键，伪造随机 `<digest>` 路径段也无法穿透缓存 | 无状态签名 URL（把标题编码进 URL）：App 改私有或删除后旧链接仍能打开且泄露标题；纯静态单张通用图：所有 App 预览图长得一样，也无法衔接后续多模板需求 |
| 纯 Go 渲染 1200×630 PNG，内置 `gofont`（Latin/Mono）+ 精简版 OFL 开源中文字体子集（GB2312 全部 6763 个汉字，约 1.9 MiB） | 保持无 CGO、`distroless/static` 零外部依赖；服务端与常见用户 App 大量使用中文标题，纯 Latin 字体无法显示中文标题；`cmd/tinyhost` CLI 不 import `internal/og`，CLI 体积零增长 | 仅用 Latin `gofont`：中文标题只能退化显示英文 slug，首页中文描述无法渲染；嵌入完整 10+ MB CJK 字体：二进制膨胀过大；无头浏览器截图：破坏单二进制/distroless 架构 |
| `robots.txt` 显式对社交预览 Bot 放行 `Allow: /`（禁止 `/_/api/`），其余 `User-agent: *` 保持 `Disallow: /`，保留 `X-Robots-Tag: noindex` | 兼顾「不被搜索引擎收录」和「主流社交平台稳定抓图」两项目标，无需改变 `preview_test.go` 对 `X-Robots-Tag: noindex` 的约束 | 全站改 `Allow: /`：允许搜索引擎和通用爬虫全站抓取；保持全站 `Disallow: /`：Twitterbot/Slackbot/Telegram 部分链路继续拒抓 |
| 不改数据库 schema、不改 `internal/api` DTO、不改 `tinyhost.json` 结构 | 本期只解决 OG 元数据与默认预览图稳定性，零迁移风险、易于平滑升级与回退；`og.Card.Template` 字段先以 `"default"` 占位，后续模板切换功能直接复用 | 本期同步加 DB `og_template` 列和后台预览 UI：超出当前任务边界（属于下一条 todo） |

### 数据变动

- **无 SQLite schema 变动，无数据迁移**（保持 `user_version=4`）。
- **无 `internal/api` DTO 或 `--json` 输出结构变动**。
- **新增依赖**（仅服务端引入，`cmd/tinyhost` 禁止依赖）：
  - `golang.org/x/net`（使用 `golang.org/x/net/html`）
  - `golang.org/x/image`（使用 `font`、`font/opentype`、`font/gofont`、`webp`、`math/fixed`）
- **新增嵌入式字体资源**：`internal/og/fonts/` 下放置 SIL OFL 1.1 许可的精简 CJK 子集 `.ttf`（`NotoSansSC` 子集，覆盖 GB2312 全部 6763 个汉字 + CJK 标点 + 全角符号，约 1.9 MiB）及 `OFL.txt` 许可文件，另附可复现构建脚本 `scripts/build-og-font.sh`。

### 接口变动

#### 1. 新包 `internal/og`

```go
package og

const (
    CardWidth       = 1200
    CardHeight      = 630
    DefaultTemplate = "default"
    HeadScanLimit   = 256 << 10 // 256 KiB
)

// ImageInfo describes a probed raster image for og:image structured tags.
type ImageInfo struct {
    Width, Height int
    MIMEType      string // image/png, image/jpeg, image/gif, image/webp
}

// PageMeta supplies fallback metadata and URL context for one served HTML page.
type PageMeta struct {
    CanonicalURL   string // absolute URL without query/fragment, e.g. https://tinyhost.space/demo/
    FallbackTitle  string // manifest.Title -> app.Title -> slug (or "tinyhost preview")
    FallbackDesc   string // concise fallback when HTML has no description
    SiteName       string // "tinyhost"
    DefaultImage   string // absolute URL of /_/og/...png (1200x630 image/png)
}

// Extracted holds metadata read from an HTML head prefix without mutating it.
type Extracted struct {
    Title       string // og:title -> twitter:title -> <title>
    Description string // og:description -> twitter:description -> <meta name="description">
    HasDocument bool   // true when <head>...</head> or <html>+<body> was found
}

// Card defines the visual inputs for rendering a 1200x630 PNG preview image.
// Template defaults to DefaultTemplate ("default") and leaves room for future templates.
type Card struct {
    Template    string
    Title       string
    Description string
    SiteName    string
    DisplayURL  string // e.g. "tinyhost.space/sales-report/"
    Badge       string // e.g. "", "v3", "Preview"
}

func (c Card) Digest() string // 16-char lowercase hex SHA-256 over renderVersion + template + fields

// Extract inspects up to HeadScanLimit bytes of HTML to pull title/description for card generation.
func Extract(prefix []byte) Extracted

// Rewrite inspects an HTML prefix, preserves all existing non-empty og:*/twitter:* tags,
// absolutizes relative OG/Twitter URLs, optionally probes a single local og:image for missing
// width/height/type, and injects missing baseline OG/Twitter tags near the top of <head>.
// Returns changed=false when the input is not an HTML document or no changes are needed.
func Rewrite(prefix []byte, page PageMeta, probeLocal func(absURL string) *ImageInfo) (out []byte, changed bool)

// ProbeImage reads at most 64 KiB to decode raster dimensions and MIME type (PNG/JPEG/GIF/WebP).
func ProbeImage(r io.Reader) *ImageInfo

// Renderer renders Cards to PNG with a bounded thread-safe in-memory LRU cache keyed by Card.Digest().
type Renderer struct { /* ... */ }

func NewRenderer(cacheSize int) (*Renderer, error) // default cacheSize = 64
func (r *Renderer) RenderPNG(card Card) ([]byte, error)
```

#### 2. HTTP 路由与响应头变动（apps 域名）

- **新增只读路由**（仅接受 `GET` / `HEAD`，其余返回 `405`）：
  - `GET /_/og/root/{digest}.png`：服务首页默认预览图。
  - `GET /_/og/c/{digest}/{segment}/{path...}`（路径以 `.png` 结尾，去掉 `.png` 后为版本内 HTML 文件路径）：公开 App（主入口、`@vN`、`@<hash>`）的默认预览图；私有 App 未带 viewer 会话返回 `401` + `Cache-Control: no-store`，带 viewer 会话返回 `200` + `Cache-Control: private, no-cache`；已删除或非 HTML 文件返回 `404`；已过期 App 预览返回 `410`。
  - `GET /_/og/p/{digest}/{token}/{path...}`（同上去 `.png`）：临时预览的默认预览图；不存在返回 `404`，已过期返回 `410`。
  - 所有 `/_/og/` 图片响应头：`Content-Type: image/png`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`、`ETag: "<card-digest>"`；公开且 `{digest}` 等于当前 `card.Digest()` 时返回 `Cache-Control: public, max-age=31536000, immutable`，`{digest}` 过期时仍返回当前卡片但用 `Cache-Control: no-cache`。
- **更新 `GET /robots.txt`**：显式允许社交预览爬虫访问 `/` 且禁止 `/_/api/`，其余 `User-agent: *` 保持 `Disallow: /`。
- **更新 `RootView`**（`internal/server/distribution.go`）：仅新增 `OGImageURL string` 字段，不改动已有字段。

### 风险与待定

- **Telegram 服务端强缓存**：即使线上升级后修复了 OG 标签，Telegram 对历史上已分享过的旧 URL 仍会缓存旧的空白/异常状态；上线验收时需通过 `@WebpageBot` 刷新或带 `?v=...` 测试新链接，这是 Telegram 平台机制所致（需在验收说明中提示）。
- **CJK 字体子集覆盖范围**：按确认的 GB2312 字集覆盖全部 6763 个汉字，但生僻字、繁体异体字、日韩假名/谚文或 emoji 可能不在子集内。实现必须通过 `sfnt.Font.GlyphIndex` 检查字形存在性：缺失字形跳过而不画豆腐块 `□`；若标题过滤后无可用字符则回退显示 ASCII `slug` / 域名。
- **Cloudflare 边缘层**：线上 `tinyhost.space` 经 Cloudflare 代理（Bot Fight Mode 已关闭、Cache Rules bypass）；上线后仍需实际用 `TelegramBot` UA 和真实 Telegram 聊天验证 Cloudflare 未对 `TelegramBot` 触发质询或改写响应头。
- **HTML 注入对 ETag 的影响**：当页面发生 OG 补齐或相对路径重写时，响应体字节与原始 blob 不同，响应 `ETag` 改为基于 `blob + rewrittenPrefix` 的哈希（`"og-<hex>"`），确保标题/slug 变化后条件请求不会误返 304；未发生改写的文件（非 HTML、片段、或已有完整绝对 OG 标签的 HTML）继续沿用原 `"` + `file.Blob` + `"`。注意生产恢复演练脚本若对完整 HTML 页面校验原始 blob sha256，应以静态资源或 `tinyhost pull` 校验，或使用非 `<head>` 测试页。

> 以上是用户确认过的决定，实现时要偏离先问用户；用户不在场就选最保守的做法继续，交付时第一条汇报。以下是实现细节，可以按实际调整，改的地方写一句原因。

### 现状

- `internal/server/server.go`：
  - `Handler()`（117–198 行）统一设置 `X-Content-Type-Options: nosniff`、`Referrer-Policy: strict-origin-when-cross-origin`、`X-Robots-Tag: noindex`；按 `Host` 分流后，apps 域名依次走 `/_/api/v1/` → `s.distribution`（`/`、`/skill.md`、`/install.sh`、`/_/static/`、`/_/dl/`）→ `/_/auth` → `/_p/` → `s.content`。
- `internal/server/content.go`：
  - `content()`（17–109 行）处理 `/robots.txt`（28–32 行，硬编码 `User-agent: *\nDisallow: /\n`）、`slug.ParseRef`、去末尾斜杠 301、改名 301、私有 App 鉴权（74–90 行，在查版本和文件之前执行，设置 `Cache-Control: no-store` 或 `private, no-cache`）、App 预览分流与 `Store.ResolveVersion`。
  - `resolveContent()`（111–173 行）解析路径、`index.html` / `.html` / `404.html`，最终调 `serveFile()`（193–221 行）直接把 `s.Blobs.Open(file.Blob)` 交给 `http.ServeContent`。
- `internal/server/previews.go` 与 `internal/server/apppreviews.go`：
  - `previewContent()`（`previews.go:97–131`）与 `appPreviewContent()`（`apppreviews.go:77–108`）最终均复用 `s.resolveContent`。注意 `appPreviewContent` 当前构造的 `&store.Version{BaseLayer: *p.Layer}` 未填 `Manifest`（`p.Manifest` 已有，应顺手带上）。
- `internal/server/distribution.go` 与 `internal/server/views/root.html`：
  - `root.html` 只有 `<title>`、`<meta name="description">` 和 SVG icon，无任何 `og:*` / `twitter:*` 标签。
- `internal/server/export.go` 与 `internal/bundle/export.go`：
  - 下载版本直接从 `s.Blobs` 读取原始文件块，不经过 `content.go`，天然与 HTTP 层 OG 注入解耦。
- `skill/SKILL.md` 与 `internal/cli/testdata/golden/skill.json`：
  - `skill/SKILL.md` 嵌入到 `skill` 包，同时由 `/skill.md` 和 `tinyhost skill` 输出；修改 `SKILL.md` 时需同步更新 `internal/cli/testdata/golden/skill.json` golden 快照。
- `cmd/tinyhost/main.go`：
  - 只导入 `internal/cli`，不包含服务端、SQLite 及任何图像/HTML 解析依赖。

### 逻辑变动

#### T1：独立模块 `internal/og`（HTML 解析修补 + PNG 卡片渲染 + 字体与单测）

1. **`go.mod` / `go.sum`**：引入 `golang.org/x/net` 与 `golang.org/x/image`；验证 `go list -deps ./cmd/tinyhost` 不包含 `internal/og` 或 `golang.org/x/image`。
2. **`scripts/build-og-font.sh` + `internal/og/fonts/`**：
   - 准备 SIL OFL 1.1 的精简简体中文字体子集 `.ttf`（`NotoSansSC` 的 GB2312 全部 6763 个汉字 + 标点）与 `OFL.txt`，通过 `//go:embed` 打包进 `internal/og`。
   - 提供可复现的 `scripts/build-og-font.sh` 记录来源、字符集和生成命令。
3. **`internal/og/html.go`**：
   - 使用 `html.NewTokenizer(bytes.NewReader(prefix))` 逐 token 扫描并累加 `len(z.Raw())` 精确记录字节偏移：
     - 遇到 `<script>` / `<style>` / `<noscript>` / `<template>` 跳过直至对应闭合标签；忽略注释。
     - 记录 `<head>` 开始/结束位置、首个 `<meta charset=...>` 或 `<meta http-equiv="content-type"...>` 的结束位置（作为顶部插入点，紧跟 charset 之后）、`<html>` 与 `<body>` 的位置（支持无 `<head>` 但有 `<html>` + `<body>` 的完整文档）、`<base href>`（仅当相对或同源时用于解析相对路径）、`<title>` 文本、`<meta name="description">`。
     - 收集 `<head>` 内所有 `og:*` 与 `twitter:*` 的 `<meta>` 标签（同时检查 `property` 和 `name`，转小写去空白；记录标签原始字节区间和 `content` 原始值与解码值）。
     - 读到 `</head>` 或 `<body>` 立即停止扫描。
   - **非覆盖合并规则**：
     - 仅当某个字段在现有标签中不存在（或 `content` 去空白后为空）时才视为缺失。
     - 对所有已存在的 `og:image`、`og:image:url`、`og:image:secure_url`、`twitter:image`、`twitter:image:src`、`og:url`，若其 `content` 为相对 URL（非 `http://` / `https://` / `data:`）或协议相对 URL（`//...`），解析为绝对 URL 并仅重写该 `<meta>` 标签的 `content` 属性（保持其余属性和顺序）。
     - 若 HTML 已含任意非空 `og:image` / `og:image:url` / `og:image:secure_url`：绝不注入默认图；若仅有 1 个 `og:image` 且 `probeLocal != nil`，回调 `probeLocal(resolvedAbsURL)` 获取本地图片尺寸与类型，仅把缺失的 `og:image:width`、`og:image:height`、`og:image:type` **紧跟在该 `og:image` 标签后插入**。
     - 若 HTML 无 `og:image*` 但已有非空 `twitter:image` / `twitter:image:src`：把该（已补全为绝对地址的）图片同步补入 `og:image`，不注入默认图；同样支持单图本地尺寸探测。
     - 若两者皆无且 `page.DefaultImage != ""`：在顶部插入点按顺序输出 `og:image`、`og:image:width`（`1200`）、`og:image:height`（`630`）、`og:image:type`（`image/png`）。
     - 在顶部插入点按固定顺序输出其余缺失项：`og:type`、`og:site_name`、`og:url`、`og:title`、`og:description`、`twitter:card`（仅当页面有图且未设置时输出 `summary_large_image`）、`twitter:image`（仅当页面有图且未设置 `twitter:image`/`twitter:image:src` 时输出）。
     - 文本规范化：去除控制字符、折叠连续空白、限制长度（标题 ≤ 200 rune，描述 ≤ 300 rune），输出前用 `html.EscapeString` 转义。
     - 按字节偏移升序排列所有替换与插入，便于从头到尾单次线性拼接，若既无替换也无插入则返回 `(prefix, false)`。
4. **`internal/og/probe.go`**：
   - 导入 `_ "image/gif"`、`_ "image/jpeg"`、`_ "image/png"`、`_ "golang.org/x/image/webp"`。
   - `ProbeImage(r io.Reader) *ImageInfo`：限制读取前 64 KiB，调用 `image.DecodeConfig`，将 format 映射为标准 `image/*` MIME，失败或宽高 ≤ 0 返回 nil。
5. **`internal/og/card.go` 与 `internal/og/render.go`**：
   - `Card.Digest()`：对 `renderVersion`（如 `"v1"`）、`Template`、`Title`、`Description`、`SiteName`、`DisplayURL`、`Badge` 做长度定界 SHA-256，返回前 16 位十六进制。
   - 模板分发：`templateFunc` 注册表（当前注册 `"default"`，未知模板回退 `"default"`），预留后续多模板扩展点。
   - 视觉实现（1200×630 浅色主题，对齐 `admin.css`）：
     - 暖纸底 `#f6f5f1` + 顶部 6px 翡翠绿条 `#1f7a4d`；
     - 居中圆角白卡（`#ffffff`，描边 `#e2dfd6`，圆角 24px，外边距 48px，内边距 56px）；
     - 顶栏：抗锯齿绘制 tinyhost 标志（`#1c1b18` 圆角方块 + `#4cc38a` 内方块，与 `icon.svg` 同比例）+ `tinyhost` 字样 + 可选右侧胶囊徽章（`#e2f1e7` 底、`#17633e` 字，用于 `vN` / `Preview`）；
     - 主体：标题（粗体 ~54px，`#1c1b18`，最多 2 行，支持中英文混排断行与 `…` 省略）；可选摘要（常规 ~28px，`#57534b`，最多 2 行）；
     - 底栏：细分割线 `#e2dfd6` + 等宽规范路径（`#6f6a60`，~22px，过长省略）。
   - 双字体回退绘制器：主字体用 `gofont`（Bold/Regular/Mono），缺失字形查嵌入 CJK 字体；双字体都缺失时跳过该 rune（不画豆腐块）；若标题无任何可渲染字符，自动降级显示 `DisplayURL` 中的 slug/主机名。
   - 并发安全 LRU 缓存：`sync.Mutex` + `container/list` + `map[string]*list.Element`（默认 64 条），避免重复渲染。

#### T2：服务端接入、`/_/og/` 端点、`robots.txt`、首页 OG 与文档同步

1. **`internal/server/server.go`**：
   - `Server` 结构体增加惰性初始化的 `ogOnce sync.Once` / `renderer *og.Renderer`（由 `sendOG` 初始化并保留构造错误，现有 `setup(t)` 无需修改）。
   - `Handler()` 在 apps 域名下、位于 `s.distribution` 之后 / `s.content` 之前，增加 `if strings.HasPrefix(r.URL.Path, "/_/og/") { s.ogImage(w, r); return }`。
2. **`internal/server/content.go`、`previews.go`、`apppreviews.go`**：
   - 更新 `content.go` 的 `/robots.txt` 输出：显式列出常见社交预览爬虫（`TelegramBot`、`Twitterbot`、`Discordbot`、`Slackbot`、`Slackbot-LinkExpanding`、`facebookexternalhit`、`Facebot`、`WhatsApp`、`LinkedInBot`、`Applebot`、`Pinterestbot`、`Bluesky`、`vkShare`、`SkypeUriPreview`）配 `Allow: /` + `Disallow: /_/api/`，底部保留 `User-agent: *` + `Disallow: /`。
   - 定义内部上下文结构 `contentMeta{app *store.App, version *store.Version, ref slug.Ref, segment string, digest string}`（临时预览只传 token 和版本，避免带入本地路径），由 `content`、`appPreviewContent`（同时把 `p.Manifest` 赋给 `v.Manifest`）和 `previewContent` 传入 `resolveContent`。
   - `serveFile` 对 `status == 200` 且 `strings.HasPrefix(ct, "text/html")` 的响应执行 OG 处理：
     - 从已打开的 blob 读最多 `og.HeadScanLimit`（256 KiB）字节；
     - 用 `og.Extract` 拿标题/描述，组装 `og.Card` 计算 `digest` 和默认图 URL（`/_/og/c/<digest>/<segment>/<escapedFilePath>.png` 或 `/_/og/p/<digest>/<token>/<escapedFilePath>.png`）；
     - 构造 `probeLocal` 回调：检查解析出的绝对 URL 是否落在当前前缀（`AppsURL + "/" + segment + "/"` 或 `"/_p/" + token + "/"`）下，若是则还原版本内相对路径并用 `Store.LookupVersionFile` + `Blobs.Open` + `og.ProbeImage` 探测本地图片尺寸；
     - 调用 `og.Rewrite(prefix, pageMeta, probeLocal)`；
     - 若 `changed == false`：回绕 `data.Seek(0, io.SeekStart)`，完全按原逻辑返回（原 `ETag` 不变）；
     - 若 `changed == true`：用 `io.SectionReader` 包装 `patchedHTML.ReadAt`（拼接 `rewrittenPrefix` 与 `io.NewSectionReader(data, int64(len(prefix)), remaining)`，复用标准库的 Seek 边界处理）交给 `http.ServeContent`，`ETag` 设为 `"og-" + sha256(file.Blob + "\x00" + rewrittenPrefix)[:16]`。
3. **`internal/server/og.go`（新）**：
   - 实现 `ogImage(w, r)`、`rootOGCard()`、`pageOGCard(...)` 和 URL 构造/解析辅助函数：
     - 仅允许 `GET` / `HEAD`，其余返回 `405` + `Allow: GET, HEAD`。
     - 路径段校验严格复用与 `resolveContent` 一致的反穿越/禁隐藏目录/禁 `tinyhost.json` 规则，且仅允许指向 HTML 文件（`strings.HasPrefix(contentType(file.Path), "text/html")`），否则返回 `404`。
     - 权限检查：
       - `/_/og/root/{digest}.png`：公开；
       - `/_/og/c/{digest}/{segment}/{path}.png`：查 `SlugOwner`，不存在或已删除返回 `404`；若 `a.Visibility != "public"` 则要求 `s.hasSession(r, "viewer")`，未登录返回 `401` + `Cache-Control: no-store`，已登录设 `Cache-Control: private, no-cache`；若 `ref.Preview != ""` 检查 App 预览存在且未过期（过期返 `410`）；
       - `/_/og/p/{digest}/{token}/{path}.png`：查 `PreviewByToken`，不存在返回 `404`，过期返 `410`；卡片标题和描述只读 HTML（绝不读 `p.Source`）。
     - 渲染 PNG 后设置 `Content-Type: image/png`、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`、`ETag: "<card-digest>"` 和相应 `Cache-Control`，通过 `http.ServeContent` 输出（自动支持 `HEAD`、`If-None-Match` 304 和精确 `Content-Length`）。
4. **`internal/server/distribution.go` 与 `internal/server/views/root.html`**：
   - `RootView` 新增 `OGImageURL string`（由 `rootOGCard()` 的摘要生成）。
   - `root.html` 的 `<head>` 补充 `og:type`、`og:site_name`、`og:url`、`og:title`、`og:description`、`og:image`、`og:image:width`、`og:image:height`、`og:image:type`、`twitter:card`、`twitter:image`。
5. **文档与 Skill 同步**：
   - `skill/SKILL.md`：在「Prepare an App」一节补充两句说明——公开页面会自动补齐默认 OG 元数据与预览卡片，页面自写的 `og:*`/`twitter:*` 会原样保留，且相对路径的 `og:image` 会自动转为绝对 URL（建议使用 PNG/JPEG/WebP 而非 SVG）。
   - 运行 `mise exec -- go test ./internal/cli -update` 同步 `internal/cli/testdata/golden/skill.json`（不改任何 DTO 字段）。
   - `AGENTS.md`：代码地图补充 `internal/og`、`internal/server/og.go`、`robots.txt` 与服务端 HTML OG 注入不变量。

### 实施步骤

- [x] 1. **T1**：引入 `golang.org/x/net` 与 `golang.org/x/image`，生成并提交精简 OFL 中文字体子集与 `scripts/build-og-font.sh`；按 BDD 先写 `internal/og` 的行为测试与属性测试，再实现 `html.go`、`probe.go`、`card.go`、`render.go`；验证 `-race`、`go vet`、CLI 依赖隔离，并生成中英文样例卡片到 `./tmp/2026-12-18-open-graph/screenshots/` 目视确认。
- [x] 2. **T2**：按 BDD 先写 `internal/server/og_test.go`，再完成 `robots.txt`、服务端 HTML 流式注入、`/_/og/` 端点、`root.html` OG 元数据、`skill/SKILL.md`（含 golden 更新）与 `AGENTS.md`；跑覆盖测试、`go vet`、gofmt 检查，并起本地 `tinyhost-server` 用 `TelegramBot` UA 完成实机验收与样例卡片核验。

### 测试与验证

测试名写成行为句子，函数上方加 `// Behavior:` 注释；HTML 逃逸与幂等性补充固定 seed 的属性测试。

| 验收标准 | 自动测试与验证 |
|---|---|
| 1 | `internal/server/og_test.go`：校验 `/robots.txt` 对 `TelegramBot`/`Twitterbot`/`Discordbot`/`Slackbot` 等输出 `Allow: /` + `Disallow: /_/api/`，对 `*` 保持 `Disallow: /`；验证响应头保留 `X-Robots-Tag: noindex` |
| 2 | `internal/og/render_test.go` + `internal/server/og_test.go`：无 OG 标签的公开中英文页面注入完整 OG/Twitter 标签且位于 `<head>` 靠前位置（在大段内联 `<style>` 之前）；请求 `og:image` 返回 `200`、`image/png`、1200×630 PNG，支持 `HEAD` 和 `If-None-Match` 304，缓存命中并发 `-race` 通过 |
| 3、4 | `internal/og/html_test.go` + `internal/server/og_test.go`：完整 OG、仅 `og:title`、仅 `og:image`、`name="og:*"`、大写属性、仅 `twitter:image`、自定义 `twitter:card=summary`、多张 `og:image`、HTML 注释与 `<script>` 里的假 `<meta>`——均验证已有标签绝不被覆盖；属性测试验证转义防 XSS 与两次 `Rewrite` 幂等 |
| 5 | `internal/server/og_test.go`：相对路径 `./cover.png`、`../img/og.jpg`、`//cdn.example.com/a.png` 在 `/slug/`、`/slug@v1/`、`/slug@hash/`、`/_p/token/` 下均被补全为对应前缀的绝对 URL；本地 PNG/JPEG/WebP 自动在其 `og:image` 紧后面补齐缺失的 `width`/`height`/`type`（已有则不覆盖） |
| 6 | `internal/server/og_test.go`：GET `/` 含完整 OG/Twitter 标签，访问其 `og:image` 返回有效 1200×630 PNG，且现有 `distribution_test.go` 全绿 |
| 7 | `internal/server/og_test.go`：未登录请求私有 App 页面（302/401）及其 `/_/og/c/...`（401 + `no-store`）均不泄露标题；带 viewer 会话可访问且为 `private, no-cache`；回收站 App 返回 404；过期 App 预览与临时预览返回 410；临时预览 OG 文本与卡片均不含 `preview.Source` |
| 8 | `internal/server/og_test.go` + 现有全套 server 测试：大体积 HTML（> 256 KiB）流式返回精确 `Content-Length`、`Range`、`HEAD`、`If-None-Match`；纯片段（如 `"hello"`）和 404 页原样输出；`export` / `pull` 返回原始未改动 HTML 字节；现有 `server_test.go`、`preview_test.go`、`export_test.go`、`distribution_test.go` 不改且全绿 |
| 9 | 本地实机验收：启动 `tinyhost-server serve --insecure-cookies`（`localhost:3471` / `admin.localhost:3471`），用 `curl -A "TelegramBot (like TwitterBot)"` 实测 `/robots.txt`、`/`、无 OG 中文/英文公开 App、带相对 `og:image` 的公开 App、带外部绝对 OG 的公开 App、临时预览、私有 App；把生成的 PNG 卡片保存到 `./tmp/2026-12-18-open-graph/screenshots/` 并查看渲染效果 |
