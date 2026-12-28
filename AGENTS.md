# tinyhost

给 Agent 用的自托管静态网站发布服务。Agent 用 CLI 把一个目录发布成 App（`tinyhost.space/<slug>/`），每次发布生成一个不可变版本。Agent 通过设备授权自助接入，Owner 在后台（`th.reorx.com`）批准。apps 用独立的注册域名，是为了不和 reorx.com 下其他用 cookie 的服务同站（spec 原来写的是 `th.reorx.com` / `th-admin.reorx.com`）。Go 编写，无 CGO，存储是 SQLite 加内容寻址的文件块。开发方法论是 BDD：先写行为测试，再实现。

## 现状

- 2026-12-29：`v0.4.0` 已上线，后台可预览分享卡片、选择纸卡、大字或图标，CLI 支持 `deploy --og-template`。数据库已升至 v5，回退到 0.3.0 必须恢复升级前快照。

- 2026-12-28：`v0.3.0` 已上线，公开页面自动补齐社交预览标签和默认 PNG，robots.txt 放行 Twitterbot 等预览爬虫。后台可下载任意版本的 zip。数据库仍为 v4，可直接回退至 0.2.0。

- 2026-11-02：M1 核心发布、M2 授权与后台、M3 预览与分发已完成，都经过本地真实浏览器验收（截图在 `tmp/2026-11-02-m1-core-publish/`、`tmp/2026-11-02-m2-*`、`tmp/2026-11-02-m3-ui/`）。M3 的 Linux 容器安装验收并入 M4 验收 2。总 plan 和四期 spec 在 `kb/plans/2026-11-02-tinyhost*.md`。
- 2026-11-03：M4 上线完成，正式版 `v0.1.0` 已发布 Release 和 ghcr 镜像，仓库公开在 `github.com/reorx/tinyhost`（MIT）。线上 apps `https://tinyhost.space`、后台 `https://th.reorx.com`，用 Docker Compose 运行镜像，用真实 Agent 和手机做过端到端验收。生产部署配置和运维 SOP 在独立的 deploy 仓库（见用户全局 CLAUDE.md 的 DevOps 约定）的 `kb/docs/tinyhost.md`，本仓库不存生产服务器细节、凭据和部署总结。验收发布时要核对线上服务的版本头和 CLI 版本一致。
- 2026-11-03：`v0.1.1` 上线，后台 Agent 页新增可复制的 quickstart 指示（plan `kb/plans/2026-11-03-agent-quickstart.md`）。
- 2026-11-03：`v0.1.2` 上线，后台 App 详情页可以把文件夹、zip 或 html 直接上传成新版本（plan `kb/plans/2026-11-03-manual-upload.md`）。线上后台站点的请求体上限和 apps 一样是 60MB（在 deploy 仓库的 Caddy 模板里）。
- 2026-11-19：`v0.2.0` 上线，新增 `rollback`（只换 App 包、保留当前数据）和 `preview --app` → `publish`（按内容哈希审核后发布），schema 升到 v4（总结见 `kb/sessions/2026-11-19-th-rollback-preview.md`）。0.1.2 的镜像读不了 v4 的库，回退要恢复升级前的快照。线上没有覆盖 `TINYHOST_NOTIFY_EVENTS`，新事件随默认值推送。
- **仓库是公开的**：提交、`kb/`、总结里不写密值、token、IP、OSS bucket 名，也不写 reorx.com 上其他服务的安全弱点。运维细节写进 deploy 仓库。

## 关键约束

- 受控操作（发布、删除、批准授权、改设置）只接受两种鉴权：
  - Agent API：`Authorization: Bearer`。
  - admin 域名：`__Host-th_admin` 会话，并且每个 POST 都要校验 Origin。

  apps 域名上的 cookie（`__Host-th_view`）只能用来读私有内容，任何写接口都不能接受它。原因：apps 域名托管的是不可信的 Agent 产出，同域的脚本能带上该域名的所有 cookie。
- 用户内容永远不在 `/` 和 `/_/` 下提供，服务端也不发 `Service-Worker-Allowed`。
- App 内容只用相对路径：主入口、`@vN`、`@<hash>`、`/_p/` 四种前缀共用同一份文件。
- 新版本的生成方式：拿主入口当前指向的版本，替换其中一层（App 包层或某个覆盖目录层）。
- token、会话 ID、票据只存 SHA-256；明文只出现一次。唯一的例外是预览 token：它是短期的，而且后台要显示链接，所以存明文，它也不能授权任何写操作。数据库文件权限是 0600。
- `internal/api` 的 DTO 和 `--json` 输出从 M1 起冻结：字段只增不改，新增字段必须可选。
- 服务端核心不 import `internal/notify`。事件通过回调传出，由 `cmd/tinyhost-server` 接线。

## 约定

- Go 版本由 mise 管理（`mise.toml`，当前 1.27.3），命令前加 `mise exec --`。Go 代码保持 gofmt 格式、一行一条语句。CLI 用 stdlib `flag` + `register(&command{...})`，SQLite 的打开方式和迁移照 `~/Code/hookploy`。
- 日志一律用 slog 输出 JSON。
- 测试名写成行为句子，函数上方加 `// Behavior:` 注释。`--json` 输出用 golden 快照，更新命令：`go test ./internal/cli -update`。
- 本地手动验证用 `localhost:3471`（apps）和 `admin.localhost:3471`（admin），服务端加 `--insecure-cookies`。

## 代码地图

- `internal/version`：`Version` 变量，用 `-ldflags -X` 注入。
- `internal/token`、`internal/slug`：凭证的生成和哈希；slug、`@vN` 与 12 位十六进制预览引用的解析（`ParseRef`）。
- `internal/blob`：内容寻址存储。Put 写完才原子发布；复用同一块时刷新 mtime。临时目录和 blobs 目录必须在同一个文件系统上（发布用硬链接）。
- `internal/bundle`：目录或单文件打包成 tar.gz，服务端流式安全解包。根目录的 `tinyhost.json` 只当元数据，不作为网页文件提供。Pack 生成的临时文件由调用者清理。`CheckAbsolutePaths` 只在 CLI 侧扫描 HTML/CSS/JS 等文本里的绝对路径，结果放进 `Summary.PathWarnings`（File/Line/Text），不阻止上传；单个文件最多扫 1MiB，每个文件最多 5 条、总共最多 20 条。
- `internal/bundle` 另有 `UnpackZip`（`zip.go`），只用于后台上传：语义对齐 `Unpack`，另外忽略 `__MACOSX` 和 `node_modules`，在根目录没有 `index.html` 时去掉唯一一层外壳；缺 index 时返回带候选目录的 `MissingIndexError`（满足 `errors.Is(err, ErrNoIndex)`）。`Unpack` 和 Agent 接口的行为不变。
- `internal/store`：内嵌 `schema.sql`，用 `user_version` 迁移。`CommitAppVersion` / `CommitDataVersion` 在一个事务里写层、版本、主入口；参数里的 app 用 ID；数据层的路径要预先加上规范化的覆盖目录前缀。`LookupVersionFile` 在覆盖层里找不到文件时不回落到 App 包层；补 `.html`、404 等 HTTP 策略由 server 负责。
  - M2（`user_version=2`）新增授权申请、会话、查看票据、settings、`slug_redirects`。`PollDevice` 在一个事务里创建并消费 client。`SlugOwner` 同时查现名和历史跳转；`CreateApp` 上的插入触发器阻止复用旧 slug。
  - M3（`user_version=3`）新增 `previews`，在 `previews.go`：按 (client, local_key) 唯一，`CommitPreview` 原子替换层和到期时间。GC 先把过期预览的 layer 置 NULL，七天后删除整行；孤儿层的两处判断（`OrphanLayers` / `DeleteOrphanLayer`）都要把 `previews.layer` 算作引用。`Store.Open` 会把新建和已有的数据库设为 0600。
  - v4 增加 `app_previews` 以及版本来源 `rollback_of`、`preview`。`apppreviews.go` 按 App 和包摘要续期，保存完整摘要检查短哈希碰撞。rollback、publish 和 deploy 在一个事务里读取主入口的覆盖层并生成版本。两种预览都计入 GC 的层引用。
  - v5 增加 `apps.og_template`，默认 `default`（纸卡）。后台 `SetOGTemplate` 不生成版本，Agent `CommitAppVersionWithTemplate` 与版本一起提交。v0.3.0 不能打开 v5，升级前要做快照。
- `internal/og` 解析 HTML 前 256 KiB，按字节偏移补缺失的 OG / Twitter 标签，把相对图片和页面 URL 补成绝对地址。纯 Go PNG 卡片使用内嵌 GB2312 字体和摘要 LRU，CLI 不引入该包。
- `internal/server/og.go` 只改 200 HTML 响应，下载仍读原 blob。`/_/og/` 在读缓存前复用内容鉴权和预览到期检查，临时预览不读取 source。`/robots.txt` 仅放行社交预览爬虫，排除 API，保留 noindex。
- `internal/server/share.go`：后台详情的 `AppView.Share` 和 `GET /apps/{slug}/share-image`。详情页 `?share=<hash>` 和图片的 `?preview=<hash>` 复用 `previewVersion` 叠加实时数据，按主入口 URL 计算发布后的效果。后台和公开页面共用 `rewriteHead`，再用 `og.ReadShared` 读完整结果。自带图只允许包内四种位图，探测类型并加 sandbox。后台 `POST /apps/{slug}/og-template` 用 `template` 字段，`admin.js` 点选只换大图。
- `internal/distribution`：`/_/dl/` 下载代理，只提供当前版本 `checksums.txt` 里列出的单段文件名；从远端下载、命中缓存、读本地 `--dl-dir` 时都校验 SHA-256，临时文件校验通过后才 rename。远端缓存在 `<data-dir>/dl/<version>/`。`scripts/dist.sh`（`make dist VERSION=…`）生成六个平台的 CLI 包（Windows 是 zip，其余 tar.gz）、linux amd64/arm64 与 darwin arm64 的服务端包和统一的 checksums；文件名里的版本不带 `v`，macOS 上打包用 `COPYFILE_DISABLE=1` 避免 AppleDouble 混进包里。`scripts/accept-install.sh` 在全新的 HOME 里验证安装、skill 和 login（验收 6）。
- `internal/notify`：容量 100 的异步队列，默认事件 `device.requested` / `app.created` / `app.deployed` / `app.rolled_back` / `app.preview_published`；ntfy 和 webhook 每个请求 10 秒超时、不重试，队列满或发送失败只记日志。事件消息的组装和回调接线在 `cmd/tinyhost-server/notify.go`。`device.requested` 的 detail 里不能放 device_code（它是秘密）。
- `internal/api`：HTTP API 和 CLI `--json` 共用的 DTO，接口契约见 `docs/json-output.md`。CLI 直接输出这些 DTO，不输出 store 的模型。
- `internal/server`：按 Host 分流、只认 Bearer 的 Agent API、内容解析、GC。`/_/health`（`health.go`）在 Host 分流之前处理，任何 Host 都能访问，不需要凭证，只返回 `ok` 和版本头；它用 `Store.Ping` 查一次数据库，失败返回 503，不进请求日志。`Server.Now` 可注入时钟；`OnEvent` 在审计记录落库后通知上层。上传和 GC 之间有一把生命周期锁，保护「blob 写完到 SQL 提交」这段窗口，上传之间仍然并发。
- `internal/server/upload.go`：后台 `POST /apps/{slug}/upload`，是后台唯一返回 JSON 的写接口（会话和 Origin 仍由 `adminMiddleware` 管）；`application/gzip` 走 `bundle.Unpack`，`application/zip` 先落盘到 `<data-dir>/tmp` 再 `UnpackZip`。详情页 `?uploaded=N` 横幅里的绝对路径警告在渲染时从 blob 重新计算（`versionPathWarnings`，有扫描量上限）。接口和 view model 见 `kb/sessions/2026-11-03-th-manual-upload.md`。
- `internal/server/previews.go`：预览 API 只认 Bearer，列表和删除按 client 隔离；DELETE 除了 ID 也接受链接里的 token，但仍检查创建者。`/_p/{token}/` 不需要登录，公开读取，内容解析复用 `content.go` 的 `resolveContent`；按 `Server.Now` 判断到期，过期就返回 410。
- `internal/server/apppreviews.go` 处理 App 预览、publish 和 rollback 的 Bearer API。`content.go` 在鉴权后解析预览，叠加主入口的实时数据并使用 no-cache。后台回滚表单和详情页的预览区块见 `kb/sessions/2026-11-19-th-rollback-preview.md` 的「页面清单增量」。
- `internal/server/distribution.go`、`errors.go`：apps 根路径说明页、`/skill.md`、`/install.sh`、apps 域名的 `/_/static/`（服务端自己的可信资源，不是用户内容），以及后台的通用错误页。admin 的业务错误输出 HTML 错误页，Agent API 仍是 JSON，状态码都不变。这两页的路由和 view model 见 `kb/sessions/2026-11-02-th-m3-dist.md`「页面清单增量」。所有 Agent API 响应（包括错误）都带 `X-Tinyhost-Version`。
- `internal/server/admin.go`：admin 域名的路由都加在 `adminHandler` 里，`adminMiddleware` 统一负责会话检查和所有 POST 的 Origin 校验。模板和静态文件在 `views/`，用 embed 打包；handler 传给模板的是具名 view model，路由、表单字段名、view model 字段只增不改。`Server.Now` 同时控制 token、会话、设备授权和限速的时钟。admin 页面的 CSP 统一是 `form-action 'self'`，只有 `/login` 的响应额外允许 apps 源：登录后的 302 链最后一跳是 apps 域名的 `/_/auth`，Chrome 把整条链都算作表单提交，不放行就回不到私有 App（见 `kb/sessions/2026-11-02-th-m2-fix2.md`）。没设密码时，只有 GET/HEAD 的规范 `/static/` 路径会放行到 mux（初始化页要用到 CSS 和图标），其他路径都返回初始化页。
- `internal/server/console.go`：后台业务页面的 handler 和 view model。所有页面的路由、表单字段、view model 字段见 `kb/sessions/2026-11-02-th-m2-console.md` 的「页面清单」和 `kb/sessions/2026-11-02-th-m3-preview.md` 的「页面清单增量」（后台预览页、apps 域名的过期页）、`kb/sessions/2026-11-03-th-agent-quickstart.md` 的「页面清单增量」（Agent 页的 quickstart 面板），改界面前先读。新增的 App 写操作用 `ownerAppEvent` 记审计，保留 AppID。
- `internal/server/views/`：`shared.html` 定义 `meta`、`assets`（参数是静态前缀：admin 用 `"/static"`，apps 域名用 `"/_/static"`，都是绝对路径，所以在 `/_p/<token>/` 下任意深度都能加载）、`head`（参数是页面标题，等于 `meta` + 标题 + `assets "/static"`）、`nav`（参数是当前页 key：`apps` / `previews` / `trash` / `agents` / `events`）、`brand`（后台）、`site-brand`（apps 域名，不带「后台」）、`audit`、`action`（动作码 → 中文）、`visibility`、`code`（验证码加连字符）和 `i-*` 图标。apps 域名的 `root.html`、`preview-expired.html` 不放后台导航，也不能出现表单或密码框（有测试检查）。错误页 `error.html` 用 solo 布局，要保留 `data-error-page` 标记。`static/upload.js` 只在 `app.html` 加载：浏览器里把文件夹或散文件打成 tar.gz（自己写 tar 头），zip 原样上传。样式全部在 `static/admin.css`，浅色和深色的令牌在 `:root`；全局 `[hidden]` 带 `!important`，因为 `.btn` 的 display 会盖过它。`static/admin.js` 负责 `data-confirm`、quickstart 名称替换（`[data-quickstart-text]`，名称规则 `^[A-Za-z0-9._@-]{1,64}$` 只在这里校验）、`<time data-ts>` 按本地时区显示、`data-copy`、`data-back`（有历史记录时才显示）和账户菜单。CSP 不允许 `style` 属性、`<style>` 和内联 `<script>`，样式只能写进 CSS 文件。操作记录页的审计表要保持字面量 `<table>`，筛选放在表格前面（测试按它切分）。模板和静态文件是 embed 进去的，改了 `views/` 之后要重新 build `tinyhost-server` 再做本地验证。
- `internal/store/console.go`：`RenameApp` 在一个事务里改名并预留旧名；`DeleteVersion` 在同一事务里拒绝删除当前版本；恢复和立即清理只作用于回收站里的 App。`Events` 返回最近 200 条，按稳定的 App ID 筛选，App 清理后审计记录仍在。旧 slug 的预留在 App 被清理（purge）后释放。
- `internal/cli`：Agent 用的 CLI，stdlib `flag` + `register` 分发。远端命令直接输出 `internal/api` 的 DTO；JSON 的成功和错误都走 stdout，警告走 stderr。服务器地址的优先级：`--server` > `TINYHOST_SERVER` > `os.UserConfigDir()/tinyhost/config.json`。凭证按服务器分别保存，环境变量 `TINYHOST_TOKEN` 优先；凭证文件和待完成的 login 申请都以 0600 原子写入。`login` 等待超时退出码 4，再运行会继续同一个申请。`skill` 从根目录 `skill/` 包嵌入并渲染。CLI 只在能解析成语义版本、且比服务器旧时，在 stderr 末尾提示升级，dev 版本不提示，不影响 stdout 和退出码。`preview` / `previews` / `previews rm`：本地 `previews.json` 把「服务器|绝对路径」映射到 local_key，也以 0600 原子写入；`--new` 会换一个新 key 并保存，之后不带 `--new` 的 preview 更新的是新链接。deploy、data push、preview 的路径警告走 stderr，`--json` 输出里多一个可选的 `warnings`。只读的 GET 遇到连接失败或 502–504、520–524 时最多再试 2 次；上传、promote、DELETE 等写请求永远只发一次。
  - `deploy --og-template default|poster|icon` 对应 `og_template` 查询参数，和 `--no-promote` 冲突。客户端本地检查名字，服务端用 `og.ValidTemplate` 在解包前复查。仅显式设置时返回 `DeployResult.OGTemplate`，旧服务器缺字段时只警告。
  - `preview --app SLUG` 显式创建 App 预览，无需本地 key。`previews --app` 列出有效预览。`publish` 接受当前服务器的预览根链接或 slug + hash。`rollback` 新建版本并保留当前数据，`promote` 切换完整快照。
- `skill/`：`SKILL.md`、`install.sh` 和 `quickstart.txt` 都 embed 进来。`Quickstart(server, name)` 生成后台 Agent 页给 Owner 复制的指示（空名让 Agent 自己起名；`QuickstartNamePlaceholder` 供 JS 替换，替换结果必须等于服务端生成的同名版本，有测试）；`InstallAvailable(build, local)` 判断 install.sh 能否用（dev 构建且没有 `--dl-dir` 就不能），`RenderInstall` 和后台页共用。`Render(server)` 填入服务器地址和构建版本，`/skill.md` 和 `tinyhost skill` 共用它，所以服务器和 CLI 要用同一个 VERSION 构建。`RenderInstall` 对 shell 和 JSON 做安全引用。安装脚本写 `config.json`（0600）的目录必须和 Go 的 `os.UserConfigDir` 一致：macOS 是 `~/Library/Application Support/tinyhost`，Linux 遵守 `XDG_CONFIG_HOME`。`install.sh` 的所有动作都在 `main` 里，最后一行才调用，防止 `curl | sh` 执行截断或重复的脚本；新增动作也要放进 `main`（有逐行截断的测试）。下载用 shell 循环重试。一行安装命令由 `InstallCommand` 生成，apps 根路径页用它，`SKILL.md` 里写同样的字面量，测试保证一致。
- `cmd/tinyhost`：只调 CLI 的 Run 并返回退出码，不引入服务端和 SQLite 的依赖。
- `cmd/tinyhost-server`：`serve` / `passwd` / `token create` / `gc` / `healthcheck` / `version`。flag 和帮助在 `flags.go`：`parseFlags` 先套用每个 flag 的 `TINYHOST_*` 环境变量再解析命令行（命令行优先），`-h` 把用法打到 stdout 并退出 0；新加 flag 时写好中文说明，帮助里会自动带上变量名。`serve`、`gc`、`healthcheck` 共用 `flags()`。`healthcheck` 只用 `--listen`，请求本机 `/_/health`，不读写数据目录。`serve` 必须给出和 apps 不同 Host 的 `--admin-url`；`--insecure-cookies` 只用于本地。数据库在 `<data-dir>/tinyhost.db`；相对的数据目录在入口处先转成绝对路径再传给 `store.Open`。
- `.github/workflows/`：CI 在 push 和 PR 时跑 gofmt 检查、测试和 vet，Go 版本和 mise 一样锁在 1.27.3。`v*` tag 触发 Release 和 ghcr 的双架构镜像；版本号带连字符的是 prerelease，镜像不推 `latest`。已推的 tag 不移动、不删除，修好后递增 rc 号。`accept-install.yml` 是手动触发的线上安装验收：输入服务器地址和期望版本，在 linux amd64/arm64 和 macOS 的 runner 上跑 `scripts/accept-install.sh`（除了 CLI 版本，还核对 whoami 的 `X-Tinyhost-Version`），证据作为 artifact 上传；每跑一次会在后台留下 3 条 `install-acceptance` 待批准申请。release 推完镜像后，两个架构各用全新的命名卷启动一次，确认以 65532 运行、能写卷、Docker 报 healthy。`accept-selfhost.yml` 是手动触发的自部署验收（输入不带 v 的版本）：在全新的 ubuntu-latest runner 上分 binary、container 两个 job，照 README「Self-host」的命令跑起已发布的版本（`/etc/hosts` 指到本机，HTTP + `--insecure-cookies`，不用 Caddy），再用 `scripts/accept-selfhost.sh` 签发 token、从实例装 CLI、发布并取回 App、检查 admin `/login`。改了 README 的自部署步骤就要重跑它。
- `Dockerfile`：直接用同版本 `make dist` 产出的服务端包，不重新编译；基于 distroless/static，只含服务端，默认以 nonroot（`USER 65532:65532`）运行，镜像里的 `/data` 属主是 65532（新命名卷自动继承），默认监听 `:3471`，`HEALTHCHECK` 调用 `tinyhost-server healthcheck --listen :3471`。本机不跑 Docker，镜像的构建、双架构、nonroot 和 healthy 验证都在 release 流水线里。生产用 Docker Compose 跑这个镜像，容器以 65532、只读根文件系统运行，数据目录 bind mount 到 `/data`。镜像的 CMD、HEALTHCHECK 和运维命令（`docker compose exec server /tinyhost-server passwd|token|gc`）依赖 `TINYHOST_DATA_DIR=/data` 和 `--listen :3471`，改 Dockerfile 的默认参数时要同步通知部署方。

## 文档

- `kb/plans/2026-11-02-tinyhost.md` — 总 plan：概念、URL、权限、安全决策、分期。实现任何一期之前，先读它和那一期的 spec。
- `docs/json-output.md` — HTTP API 与 `--json` 的输出契约，字段只增不改。
- `README.md` — 写给使用者的英文说明：安装、授权、发布、自部署和信任边界。开发约定、发布和验收记录放 AGENTS.md 或 kb 文档。用户能感知到的行为变了，要同步改 README。截图在 `docs/screenshots/`，三组都有深浅两版；改图后用 gh-markdown-preview 核对主题和宽度，用户确认预览后才提交、push。
- `SECURITY.md` — 安全模型和私下报告渠道：通过维护者 GitHub 主页联系，仓库没有开启 private vulnerability reporting。
