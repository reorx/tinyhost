---
created: 2026-12-28
tags:
  - open-graph
  - og-image
  - twitter-card
  - admin
  - cli
---

# 分享卡片：让 X 出预览，并在后台预览和选择样式

## PRD

### 背景

把 `https://tinyhost.space/mini-lingling/` 发到 X，帖子里只有链接，没有图片卡片。

**原因：X 的爬虫被 `robots.txt` 挡在门外，没有读到页面。** 线上是 0.2.0，它的 `robots.txt` 对所有爬虫写着全站禁止。证据：

- 2026-12-28 15:24:58Z 起，生产访问日志里来自美国的 `Twitterbot/1.0` 读了 `robots.txt`，之后对 `/mini-lingling/` 只发 HEAD，一次都没有 GET 页面。
- 同一时段 Telegram 的爬虫 GET 了页面，日志里没有它读 `robots.txt` 的记录。
- X 的开发文档（[2024-12 存档](https://web.archive.org/web/20241230203109/https://developer.x.com/en/docs/x-for-websites/cards/guides/getting-started)）写明 Twitterbot 遵守 `robots.txt`。

还有第二个原因：线上返回的 HTML 没有任何 `og:*` / `twitter:*` 标签。就算放行爬虫，也没有图可显示。

**两个原因都已经修好，只是没有上线。** 2026-12-18 的提交 4803082（[方案](../2026-12-18-open-graph.md)）放行了 Twitterbot，也会自动补标签和默认预览图。它已经推到 GitHub，CI 通过，但没有发版。在本地用当前 main 发布 mini-lingling 的同一份文件，标签完整，图片是 1200×630 的 PNG。

用户记过的想法在 `kb/todo.md` 第 3、4 条：

> - 优化 Open Graph 元数据——目前链接发到 Telegram 等处经常看不到预览图
> - App 详情页增加社交链接预览图区域，并把预览图生成做成相对独立的模块——能在发布前确认分享出去长什么样，也方便以后换模板：之后内置几套预览图模板，可在 App 页面切换；发布或创建 App 时也能通过参数指定或修改模板

第 3 条由 4803082 完成，上线后可以勾掉。第 4 条是这份 plan 要做的新功能。

### 目标

1. 公开 App 的链接发到 X，显示图片卡片。
2. Owner 在 App 详情页能看到分享出去的样子，并选择预览图用哪种样式；Agent 发布时也能指定。

### 功能与交互

**第一步：先上线已有的修复（v0.3.0）**

不等新功能，把当前 main 发版上线。用户能感知到的变化：

- 公开 App 的链接在 X、Telegram、Slack 等处显示图片卡片，图片用现有的「纸卡」样式。
- 后台版本表可以下载任意版本的 zip（12-04 已完成，一起上线）。
- 搜索引擎仍然不收录。

**第二步：分享卡片（v0.4.0）**

界面稿见 [app-page.png](mockups/app-page.png)，三种样式见 [styles.png](mockups/styles.png)。

1. **App 详情页新增「分享卡片」区域**，在基本信息下面、「上传新版本」上面。
   - 左边是卡片：预览图、域名、标题、摘要。内容和爬虫读到的完全一致。区域说明写「各平台排版不同，例如 X 不显示摘要」。
   - 右边是三种样式，每种带这个 App 的真实缩略图，当前样式标「使用中」。点一种，左边的大图马上换成它，保存按钮旁提示「左边是「图标」的效果，还没保存。」；点「保存」才生效，保存后对主入口、所有版本链接和 App 预览都生效。
   - 下面是一个带 `?v=` 的新链接和「复制」按钮。X 会把旧卡片保留约 7 天，换样式后用新链接分享，X 会重新抓取。
2. **三种样式**，都不需要 App 做任何准备：
   - **纸卡**：现有样式，白色卡片，带 tinyhost 标志。所有 App 默认用它，升级后样式不变。
   - **大字**：页面主题色铺满，标题放大。
   - **图标**：App 图标在左，标题和摘要在右，底色是调淡的主题色。
   - 页面没写主题色时，按 slug 从六种浅色里固定取一种。没有能用的图标时，用标题的第一个字代替。
3. **页面自带预览图时，样式不覆盖它。** 区域里显示页面自己的图，三种样式变成不可选，并说明：「index.html 写了 og:image，分享时用这张图，样式不生效。想改用样式，去掉页面里的 og:image 后重新发布。」
4. **发布前也能看**：每条有效的 App 预览多一个「看分享卡片」链接。点开后，分享卡片区域显示这份内容发布后的样子，标题旁写明「来自预览 `<哈希>`」，并有返回主入口的链接。
5. **Agent 发布时指定样式**：`tinyhost deploy --app demo --og-template icon`，新建和更新都能用。取值是 `default`（纸卡）、`poster`（大字）、`icon`（图标）。不带这个参数就保持原样。
   - 写错名字：不上传，报错并列出可用的名字。
   - 和 `--no-promote` 一起用：报错。样式属于 App，会立刻影响主入口，和「不动主入口」矛盾。
   - 服务器版本太旧、不认识这个参数：发布照常成功，CLI 提示样式没有改。
6. **说明卡片不会出现的情况**，在区域顶部提示：

   | 情况 | 文案 |
   |---|---|
   | App 是私有的 | 这个 App 是私有的，X 等平台打不开它，不会显示卡片。改成公开后，卡片是下面这样。 |
   | 还没有主入口版本 | 发布后，这里会显示分享卡片。 |
   | index.html 超过 2 MB | index.html 有 N MB。X 只读 2 MB 以内的页面，可能不显示卡片。把脚本和图片拆成单独的文件。 |
   | index.html 没有完整的文档结构 | index.html 没有 `<head>`，补不了分享信息，分享时没有卡片。 |
   | 页面自带的图不在 App 包里 | 页面写的预览图 `<地址>` 不在 App 包里，分享时没有图。 |
   | 页面自带的图超过 5 MB | 预览图有 N MB。X 只下载 5 MB 以内的图，可能不显示。 |
   | 页面自带的图在外部网站 | 预览图在 `<域名>` 上，后台不加载外部图片。（附打开链接） |

### 不做的事

- **不自动截图当预览图。** 服务端没有浏览器，加进来会破坏单文件、无 CGO 的部署方式。想用截图，Agent 可以自己截一张放进 App 包，在页面里写 `og:image`，现有功能就会用它。
- **不在后台上传自定义图片，也不在后台改标题和摘要。** 这些内容写在页面里，后台只展示。
- 样式不分版本，一个 App 一种。临时预览（`/_p/`）和服务首页固定用纸卡。
- `tinyhost.json` 不加样式字段，避免和后台设置互相覆盖。`publish`、`rollback`、`preview` 不加参数，沿用 App 当前的样式。
- 后台「新建 App」表单不加样式选项，建好后在详情页选。
- 12-04 那轮没做完的 CLI `pull` 命令不在这次范围内。

### 验收标准

第一步：

1. 线上 `robots.txt` 对 `Twitterbot` 放行，线上 `/mini-lingling/` 的 HTML 带 `twitter:card` 和 `og:image`，图片地址返回 1200×630 的 PNG。
2. 把一个新链接发到 X，帖子显示图片卡片。生产访问日志里有 `Twitterbot` 对页面的 GET。

第二步：

3. App 详情页的标题、摘要、预览图，和匿名访问主入口拿到的标签一致。
4. 选「图标」并保存后，主入口的 `og:image` 地址变化，打开是图标样式的图；操作记录里有这次修改。
5. 三种样式在下面几类页面上都能正常显示，没有方块字、文字溢出或标点出现在行首：有图标和主题色、都没有、深色主题色、长中文标题、只有表情符号的标题。
6. 页面自带 `og:image` 时，区域显示自带的图，样式不可选，主入口的标签不受所选样式影响。
7. 从 App 预览点「看分享卡片」，看到的卡片和它发布后的卡片一致。
8. `deploy --og-template icon` 在新建和更新时生效；错误的名字、和 `--no-promote` 同用都在上传前报错，App 不变。
9. 「功能与交互」第 6 条的每种情况都显示对应提示。
10. 私有 App 的样式图只有登录后台才能看到，匿名请求拿不到标题和图片。
11. 从 v0.3.0 的数据库升级后，所有 App 都是纸卡，内容和版本不变。

## Tech Design

### 方案

第一步只发版，不改功能代码。第二步在现有的 `internal/og`（解析、补标签、画图）上加两个模板，在 `apps` 表存模板名，后台页面复用公开页面的同一段补标签代码来取得展示内容。流程见 [flow.png](mockups/flow.png)。

| 决策 | 理由 | 否决的备选 |
|---|---|---|
| 先发 v0.3.0，再做新功能 | X 的问题不用等开发。v0.3.0 没有 schema 变化，出问题可以直接换回 0.2.0 镜像 | 合并成一次上线：少一次发版，但 X 要多等，而且带着 schema v5，回退要恢复快照 |
| 模板存成 App 的一列 | 用户要在 App 页面切换；换样式不该生成新版本 | 存进版本或 `tinyhost.json`：同一件事有两个来源，后台改了会被下次发布盖掉 |
| 页面自带图优先，模板不覆盖 | 沿用 12-18 确认过的约定：不改写作者自己的标签 | 加「总是用样式」开关：要删改页面里已有的多个图片标签，解析代码明显变复杂 |
| 后台展示内容取自补完标签后的 HTML，再解析一遍 | 后台和爬虫看到的必然一致，不会出现两套规则 | 后台自己按规则推导：以后改补标签规则时容易漏改 |
| 后台的图走后台域名的新地址 | 后台 CSP 是 `default-src 'self'`；私有 App 的图跨站也带不上查看 cookie | 放宽 CSP 去加载 apps 域名的图：私有 App 仍然看不到 |
| 图标只取页面 `<link>` 里声明的 PNG/JPEG/GIF/WebP | `golang.org/x/image` 没有 SVG 渲染，引入新库只为一个图标不值得 | 读 webmanifest 里的大图标：多一次文件解析，收益小，以后可以加 |

原型已验证可行：[templates.go.txt](mockups/templates.go.txt) 用现有字体和绘图函数画出三种样式，每张约 10 毫秒、40–90 KB。它是草稿，字体面每次重建、限制没加全，实现时参考版式，不要照抄。

### 数据变动

- `user_version` 4 → 5：`ALTER TABLE apps ADD COLUMN og_template TEXT NOT NULL DEFAULT 'default'`。旧 App 全部得到 `default`。
- 不加 CHECK 约束：渲染时遇到不认识的名字已经会回退到 `default`，以后删模板不用迁移。
- **升级后的库 v0.3.0 打不开**（`migrate` 拒绝比自己新的 schema），回退要恢复升级前的快照。

### 接口变动

**`internal/og`**

```go
const (
    TemplateDefault = "default" // 纸卡，沿用现有常量 DefaultTemplate 的值
    TemplatePoster  = "poster"  // 大字
    TemplateIcon    = "icon"    // 图标
)

func Templates() []string            // 固定顺序，供后台和错误提示使用
func ValidTemplate(name string) bool

// Extracted 新增
ThemeColor string   // 小写 #rrggbb；不是 #rgb / #rrggbb 时为空
Icons      []string // 按优先级排列的原始 href：apple-touch-icon 在前，rel=icon 在后

// Card 新增
Accent string // #rrggbb；空表示按 Seed 取色
Seed   string // slug
Icon   Icon   // 零值表示用首字
type Icon struct {
    Key  string                    // blob 哈希，参与摘要
    Open func() (io.ReadCloser, error) // 只在真正画图时调用，不参与摘要
}

// Shared 是爬虫最终读到的内容，从补完标签的 HTML 前缀解析。
type Shared struct{ Title, Description, SiteName, Image string }
func ReadShared(prefix []byte) Shared
```

`Accent`、`Seed`、`Icon` 只在模板用到时填。`renderVersion` 改成 `"v2"`，因为标点换行的修正会改变现有纸卡的画面。

**后台路由**

- `GET /apps/{slug}/share-image?template=<name>&preview=<hash>`：有 `template` 时返回该模板的图，不看页面有没有自带图；没有时返回页面自带、且在 App 包里的图。`preview` 可选，取该 App 预览的内容。响应头带 `Content-Security-Policy: default-src 'none'; sandbox`，类型由 `og.ProbeImage` 判定，不是四种位图之一就返回 404。
- `POST /apps/{slug}/og-template`，表单字段 `template`。成功后 302 到 `/apps/{slug}#share`，记审计事件 `app.og_template_changed`，detail 是 `{"slug","og_template"}`。
- `GET /apps/{slug}?share=<hash>`：分享卡片区域改为显示该 App 预览。哈希不存在或已过期时按主入口显示。

**Agent API 与 `--json`**（只增可选字段）

- `POST /_/api/v1/apps/{slug}/deploys` 新增查询参数 `og_template`。不认识的值在读请求体之前返回 400 `bad_request`，hint 列出可用名字。
- `api.App` 新增 `og_template`。`api.DeployResult` 新增 `og_template`，只在请求带了参数时出现；CLI 靠它判断服务器是否支持。

**CLI**：`tinyhost deploy --og-template NAME`。CLI 不引入 `internal/og`，名字由服务端校验。

### 风险与待定

- **X 是否真的出卡片，只能上线后发帖确认。** X 没有可用的验证工具。已经发出的帖子可能一直没有卡片，要重新发。第三方资料说 X 会缓存 `robots.txt` 约一天，所以上线当天不出卡片不代表修复无效。过了 24 小时仍没有时，查访问日志：没有 `Twitterbot` 的 GET，说明抓取仍被挡；有 GET 但没有图片请求，说明标签有问题。
- **`?v=` 能让 X 重新抓取，依据是第三方资料**，X 官方文档只对图片地址这样说过。上线后和上一条一起验证。无效的话去掉这个区块，文案改成等 7 天。
- **恢复演练会报哈希不一致。** deploy 仓库的演练脚本拿线上返回的 HTML 和 blob 的 sha256 比对。v0.3.0 起，公开页面的 HTML 会多出标签，要改用静态资源（如 JS、CSS）来比对。这是第一步的一部分，改 deploy 仓库的文档。
- **图标来自不可信的 App 包。** 解码前限制文件不超过 2 MiB、宽高都不超过 2048，超限或解码失败就用首字，不报错。
- **后台域名第一次返回 App 包里的字节。** 只允许位图，类型由探测结果决定，加 sandbox CSP 和 `nosniff`。不返回 SVG 和 HTML。

> 以上是用户确认过的决定，实现时要偏离先问用户；用户不在场就选最保守的做法继续，交付时第一条汇报。以下是实现细节，可以按实际调整，改的地方写一句原因。

### 现状

- `internal/og`：`Extract` / `Rewrite`（`html.go`）扫描 HTML 前 256 KiB；`Card.Digest`、`Renderer.RenderPNG`、`templates` 注册表（`card.go`）；`drawDefault`、`pair.wrap`（`render.go`）。`wrap` 会把中文标点放到行首。
- `internal/server/og.go`：`serveHTML` 组装 `og.PageMeta` 并补标签；`pageOGCard` 生成卡片；`localImage` 把绝对地址还原成包内文件；`fileOGImage` / `sendOG` 输出图片。公开图片地址是 `/_/og/c/<摘要>/<segment>/<路径>.png`，摘要包含模板名，所以换模板后地址自动变。
- `internal/server/console.go`：`consoleApp` 组装 `AppView`；`consoleAppAction` 处理设置类 POST，请求体上限 16 KiB；路由在 `admin.go` 的 `adminHandler`。
- `internal/store`：`appCols` 和 `scanApp`（`store.go`）是读 App 的唯一入口；`SetVisibility`（`console.go`）是写单列设置的样板；迁移在 `migrate`。
- `internal/server/apppreviews.go` 的 `appPreviewContent` 用预览的包层加主入口的覆盖层拼出 `store.Version`，后台看预览要复用这段。
- 主目录里未跟踪的 `internal/cli/pull_test.go` 引用了还不存在的代码，`internal/cli` 因此编译不过。**不要删改它。** 新建的 worktree 里没有这个文件，测试直接跑；只有在主目录跑时才要用 overlay 排除：

  ```bash
  echo "{\"Replace\":{\"$PWD/internal/cli/pull_test.go\":\"\"}}" > tmp/2026-12-28-og-preview-plan/overlay.json
  mise exec -- go test -overlay tmp/2026-12-28-og-preview-plan/overlay.json ./internal/cli
  ```

### 逻辑变动

**`internal/og`**

- `html.go`：`scan` 记录 `<meta name="theme-color">`（取第一个不带 `media` 的，没有就取第一个）和 `<link>` 的 `rel` / `href`。`.svg` 和 `data:` 图标跳过。新增 `ReadShared`，读 `og:*`，和 `Rewrite` 共用 `scan`。
- `render.go`：`wrap` 避免行首出现 `，。、：；！？）》」』”’…` 和对应的半角标点；新字号加进 `faces.load`，不要每次画图重建。
- 新文件 `templates.go`：`drawPoster`、`drawIcon`、取色、深浅底色选字色、首字图标。版式参考 mockups。底部左侧约 90 px 不放文字，X 会在那里叠标题。
- 图标缩放用 `golang.org/x/image/draw`，已在依赖里。

**`internal/store`**

- `App.OGTemplate`、`appCols`、`scanApp`、迁移，以及 `SetOGTemplate(app, name string) error`。名字是否有效由 server 校验，store 不引入 `internal/og`。

**`internal/server`**

- `og.go`：把 `serveHTML` 里「读前缀 → 生成卡片 → 补标签」拆成一个函数，公开页面和后台都调它。`pageOGCard` 填模板，并按 `Extracted.Icons` 的顺序用包内查找（从 `localImage` 拆出）取第一个存在且不超限的图标。`Seed` 用 slug。
- 新文件 `share.go`：`ShareView`、`shareView(app, version)`、`shareImage` handler。看 App 预览时，用预览的内容加主入口的地址和空徽章，得到「发布后」的样子。新链接的 `v` 取标题、摘要、图片地址的短哈希，卡片不变它就不变。
- `console.go` / `admin.go`：`AppView.Share`、`AppPreviewRow.ShareURL`、两条路由、`consoleAppAction` 的新分支。
- `api.go`：`deploy` 先校验 `og_template`，提交成功后调 `SetOGTemplate`；`app.deployed` 的 detail 在带参数时加 `og_template`。
- `views/app.html`、`static/admin.css`（参考 [share.css](mockups/share.css)）、`static/admin.js`（点选样式时换大图，并显示或隐藏「还没保存」的提示）、`shared.html` 的 `action`（「修改分享样式」）。没有 JS 时仍能选中并保存。CSP 不允许内联样式。

**`internal/api`、`internal/cli`**：DTO 字段、`deploy` 的参数、和 `--no-promote` 的冲突检查、旧服务器提示（stderr）。

**文档**：`docs/json-output.md`、`skill/SKILL.md`（说明三种样式，以及自带 `og:image` 优先）、`README.md` 一句、`AGENTS.md` 代码地图、`kb/todo.md` 勾掉第 3、4 条。改 SKILL 后更新 `internal/cli` 的 golden。

### 实施步骤

第一步，发 v0.3.0（用户已授权）：

- [x] 1. 在提交 4803082 上打 `v0.3.0`，等 Release 流水线通过；更新 `AGENTS.md` 现状。
- [x] 2. 在 deploy 仓库按 `kb/docs/tinyhost.md` 的流程升级：先手动备份，再改版本号并应用；同时改恢复演练的比对对象。
- [ ] 3. 验收标准 1 已通过。标准 2 等用户在 X 发帖后确认卡片和真实抓取日志。

第二步，做新功能（不用等第一步完成）：

- [ ] 4. `internal/og`：先写测试，再加主题色和图标解析、两个模板、标点换行、`ReadShared`。产出五类页面 × 三种样式的样例图，目视检查。
- [ ] 5. `internal/store` 迁移和 `SetOGTemplate`；`internal/server` 的公开页面接入模板。
- [ ] 6. 后台：分享卡片区域、图片地址、保存、App 预览入口、各种提示。
- [ ] 7. API 参数、DTO、CLI 参数、文档和 golden。`docs/json-output.md` 的 `tinyhost pull --json` 一节顺手注明 CLI 尚未提供。
- [ ] 8. 本地用真实浏览器验收桌面和手机宽度、浅色和深色，提交。
- [ ] 9. 问过用户后发 v0.4.0 并上线。升级前必须有快照。

步骤 4 只动 `internal/og/**`，可以单独分给一个人。步骤 5–8 共用 `internal/server`、`internal/api` 和文档，由同一个人做，等步骤 4 合入后开始。两部分各用一个 worktree，从本地 master 建，完成后合入本地 master。v0.3.0 的 tag 固定在 4803082，不受影响；合入后 master 带 schema v5，要修补 0.3.x 就从 `v0.3.0` 的 tag 开分支。

### 测试与验证

测试名写成行为句子，函数上方加 `// Behavior:`。

| 验收标准 | 测试 |
|---|---|
| 3、7 | 差分测试：同一份内容，后台 `ShareView` 的标题、摘要、图片，与匿名 GET 主入口后解析出的标签相等；App 预览的 `ShareView` 与 publish 之后的主入口相等 |
| 4、6 | server 测试：保存后 `og:image` 摘要变化、旧地址仍返回当前图；自带 `og:image` 的页面在三种模板下输出的 HTML 逐字节相同；未知模板 400；缺 Origin 的 POST 被拒 |
| 5 | og 测试：样例图尺寸、同一输入摘要稳定；固定 seed 的属性测试：任意标题断行后，每行不超宽、行首没有禁排标点、不丢可显示的字（截断除外）；超大或损坏的图标回退到首字 |
| 8 | CLI 测试：参数传递、与 `--no-promote` 冲突、旧服务器响应缺字段时的 stderr 提示；API 测试：错误的名字不创建 App、不生成版本 |
| 9 | server 表驱动测试，每种情况一行 |
| 10 | 匿名和只有查看会话的请求访问 `share-image` 都跳到登录；响应头检查；包里的 SVG、HTML 返回 404 |
| 11 | store 测试：v4 库迁移到 v5，数据不变；`user_version` 为 6 时拒绝打开 |
| 1、2 | 线上 curl 加真实 X 帖子，记录访问日志里 `Twitterbot` 的请求 |
