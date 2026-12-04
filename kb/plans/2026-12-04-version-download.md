---
created: 2026-12-04
tags:
  - download
  - export
  - bundle
  - cli
  - admin-console
---

# 完整下载 App 某个版本的代码和数据

## PRD

### 背景

tinyhost 的版本是不可变快照：App 包加上当时的覆盖目录（数据）。现在一个版本只能在浏览器里按 URL 一个个访问，没有办法把它整体拿回来。常见的场景：

- Agent 换了机器或丢了本地目录，想在线上某个版本的基础上继续改，然后再发布。
- Agent 要接手别人做的公开 App，需要拿到它的完整文件。
- Owner 想留一份备份，或者把某个版本交给另一个 Agent 继续做。

数据覆盖目录是 `data push` 推上去的，本地往往没有完整副本，所以「下载一个版本」要同时拿到代码和数据。

### 目标

Agent 用一条命令、Owner 在后台点一下，就能拿到某个版本的全部文件，内容和访问这个版本时看到的完全一致，可以直接修改后重新发布。

### 功能与交互

**下载到的是什么**

- 压缩包的根目录就是访问 `/<slug>@vN/` 时看到的网站：App 包里的文件，加上覆盖目录里的数据；被覆盖目录盖住、访问不到的 App 包文件不放在根目录。
- 根目录还有一份还原出来的 `tinyhost.json`（App 名、标题、数据目录说明），这样解开后的目录可以直接用 `tinyhost deploy` 发回去。
- `.tinyhost/` 目录里放下载信息：
  - 版本信息：App、版本号、说明、发布者和时间、覆盖目录和各自的推送者；
  - 每个文件的大小和校验值，以及它来自 App 包还是覆盖目录；
  - 被覆盖目录盖住的原 App 包文件，放在 `.tinyhost/shadowed/` 下，路径不变。

  发布时隐藏目录会被自动忽略，所以 `.tinyhost/` 不会被再次发布出去。
- 下载包里没有凭证、预览链接、操作记录，也没有其他 App 的任何信息。

**Agent：`tinyhost pull`**

- `tinyhost pull <slug> [vN]`：不写版本号时下载主入口当前的版本。
- 默认解到当前目录下的 `<slug>-vN/`，可以用 `--out <目录>` 指定。目标目录已存在且不为空时报错，不覆盖。
- 下载过程中逐个校验文件；任何一处不对（网络中断、内容不符）都报错，并且不会留下一个看起来完整的目录。
- 成功后输出版本号、目录、文件数、总大小、被盖住的文件数；`--json` 输出同样的信息。
- 权限：Agent 只能下载公开的 App，以及自己创建的 App（不论公开与否）。其他 App 报「没有权限」，提示请 Owner 在后台下载。
- 回收站里的 App、不存在的版本、已被清理的旧数据版本都报「不存在」；App 还没有主入口时，不写版本号会报「还没有主入口版本」。

**Owner：后台下载**

- App 详情页的版本表，每一行有「下载」链接，点了直接下载 `<slug>-vN.zip`。
- 后台下载不受 App 可见性和创建者限制。
- zip 和 Agent 下载的内容一致，只是压缩格式不同，方便在 Finder、资源管理器里直接打开。

**操作记录**

- 每次下载都在操作记录里留一条「下载版本」，记下是谁（哪个 Agent 或 Owner）、哪个版本、什么格式。
- 下载不推送通知。

### 不做的事

- 断点续传、只下载变化的文件。
- 下载回收站里的 App、下载预览（临时预览和 App 预览）。
- 后台一次打包下载多个版本或整个 App 的历史。
- 改变 Agent 现有的查看权限（Agent 仍然能列出所有 App 和版本信息）。
- 发版和上线（另行安排）。

### 验收标准

1. Agent 对公开 App 运行 `tinyhost pull <slug> vN`，得到的目录里每个文件都和访问 `/<slug>@vN/` 时一致，包括覆盖目录里的数据。
2. 不写版本号时下载的是主入口版本；App 没有主入口时报错。
3. 被覆盖目录盖住的 App 包文件出现在 `.tinyhost/shadowed/` 下，不在根目录。
4. 解开后的目录里有 `tinyhost.json`，直接 `tinyhost deploy` 能发回原 App，`.tinyhost/` 不会被发布。
5. Agent 能下载自己创建的私有 App；下载别人创建的私有 App、Owner 建的私有 App 都报没有权限，提示找 Owner。
6. 回收站里的 App、不存在的版本、被清理的数据版本都报不存在。
7. 下载途中出错时 CLI 报错，不留下看起来完整的目录。
8. Owner 在后台版本表点「下载」得到 zip，解开后和 Agent 下载的内容一致。
9. 操作记录里有「下载版本」，写明操作者、版本和格式；不推送通知。
10. 下载包里没有 token、会话、预览链接、操作记录或其他 App 的信息。
11. 现有的发布、预览、私有内容访问行为不变。

## Tech Design

### 现状

- **版本的组成**：`versions.base_layer` 是 App 包层，`version_overlays` 列出覆盖目录层（`dir` 带末尾 `/`，按 dir 排序）。层和文件（`layer_files`：`layer_id, path, blob, size`）都不可变，`blob` 就是内容的 SHA-256 十六进制。覆盖层的文件路径带着覆盖目录前缀；覆盖目录不能互相嵌套，也不能以 `.` 开头（`store.NormalizeOverlayDir`、`replaceOverlay`）。
- **访问时选文件**：`Store.LookupVersionFile`（`internal/store/versions.go:307-318`）先找第一个前缀匹配的覆盖目录，匹配到就只在那一层找，找不到也不回落到 App 包层；没有匹配才查 App 包层。所以 App 包层里落在覆盖目录前缀下的文件永远不会被提供。
- **manifest**：`tinyhost.json` 不作为文件保存，`bundle.Unpack` / `UnpackZip` 把它解析成 `bundle.Manifest{App, Title, Data}`，存在 `versions.manifest`（`internal/bundle/bundle.go:159-165`）。隐藏路径（点开头的段，`.well-known` 除外）在上传时丢弃，层里不会有。
- **解析版本**：`Store.ResolveVersion(appID, n)` 在一个事务里读 App、版本和覆盖层，`n=0` 表示主入口；App 不存在或在回收站返回 `ErrAppNotFound`，版本不存在返回 `ErrVersionNotFound`。数据库只有一个连接（`internal/store/store.go:107`），读事务期间别的请求会排队。
- **GC**：`Server.GC`（`internal/server/gc.go`）持有 `s.lifecycle` 写锁，清理旧数据版本（默认每个 App 保留最新 20 个，加上主入口）、孤儿层，再删除一小时前、不再被引用的 blob。上传类请求持有读锁。
- **Agent API**：路由在 `internal/server/server.go` 的 `Handler`，`/_/api/v1/` 下的响应统一加 `X-Tinyhost-Version` 和 `Cache-Control: no-store`；`s.auth` 校验 Bearer；错误用 `fail` 输出 `api.Error` JSON。`s.event` / `s.recordEvent` 写审计并回调 `OnEvent`；`internal/notify` 按事件名过滤，默认事件里没有下载。
- **后台**：`internal/server/console.go` 的 `consoleApp` 渲染 `app.html`，版本表行是 `VersionRow{*store.Version, PublisherName, URL, Current}`；`ownerAppEvent` 记 Owner 的审计；`shared.html` 的 `action` 模板把动作码翻成中文。
- **CLI**：`internal/cli` 的 `context.request` / `httpRequest` 发请求、把 JSON 解进 DTO，GET 在网关错误时重试，默认超时 2 分钟。

### 方案

服务端在一个读事务里把版本的元数据和所有层的文件列表一次读进内存，按 `LookupVersionFile` 的规则分成三类（app / overlay / shadowed），然后释放数据库，边从 blob 读边写压缩包，逐个校验大小和 SHA-256。包格式是 tar.gz（Agent）和 zip（后台）共用的一套布局，第一个条目是 `.tinyhost/export.json`，里面有每个文件的大小和校验值，所以 CLI 读包时能逐个校验并发现截断。`internal/bundle` 同时提供写包和读包，CLI 用读包函数解到临时目录，成功后再改名。

| 决策 | 理由 | 否决的备选 |
|---|---|---|
| 根目录放合并视图，被盖住的文件放 `.tinyhost/shadowed/` | 用户要的是「访问效果」（D3），解开就能直接改了再发；被盖住的文件仍保留，信息不丢 | 分层导出（App 包一份、每个覆盖目录一份）：需要用户自己理解覆盖规则才能还原网站 |
| 第一个条目是 `export.json`，带每个文件的 size 和 sha256 | 读包方在写任何文件前就知道完整清单，能拒绝清单外、缺失、重复、被篡改的条目；gzip 本身只有 CRC32 | 文件末尾放 checksums：读包方要等到最后才能校验 |
| 边打包边发送，不落临时文件，也不设 Content-Length | 版本可能有几百 MB，落盘占空间和时间；中途出错用 `panic(http.ErrAbortHandler)` 断开连接，chunked 传输没有结束标记，客户端必然读到错误 | 先打到临时文件再发：能给出 Content-Length，但大版本要等很久、占磁盘 |
| 准备阶段一次读完文件列表、发送期间不碰数据库 | 只有一个数据库连接，发送可能持续几分钟，持有游标会挡住所有请求 | 边查边发：省内存，但会长时间占住唯一的连接 |
| 发送期间不持有 `s.lifecycle` 读锁 | GC 等写锁时，Go 的 RWMutex 会挡住后来的读锁，一个慢下载会让所有上传卡住；blob 中途被 GC 删掉只会让这次下载失败，客户端能发现 | 持读锁保护 blob：慢客户端可以无限期阻塞 GC 和上传 |
| 准备和发送拆成两个 helper，审计在发送 helper 里 | 调用方（Agent 接口、后台）在写响应头之前拿到 store 错误，各自输出 JSON 或 HTML 错误；HEAD 只走准备，不打包、不记审计，这条规则只写一处 | 一个 helper 包办错误输出：Agent 和后台的错误格式不同 |
| tar.gz 给 Agent、zip 给后台 | tar.gz 和现有上传格式一致，CLI 能流式读并校验；zip 在 Finder、资源管理器里双击就能打开 | 都用 zip：`archive/zip` 读取需要 `ReaderAt`，CLI 得先落盘 |
| Agent 只能下载公开 App 和自己创建的 App（D2），403 提示找 Owner | 私有 App 的内容本来只有登录了后台的人能看；创建者本来就有这些文件 | 允许所有 Agent 下载：等于绕过私有 App 的查看限制 |
| `bundle.ExportFile` 定义在 `internal/bundle`，`api.ExportManifest.Files` 直接引用 | `api` 已经 import `bundle`（`bundle.Manifest`、`bundle.Warning`），反过来会循环引用；读包函数要解析文件清单 | 在 `api` 里定义：`bundle.ReadExport` 用不了 |

### 数据变动

没有 schema 变动，也没有迁移。新增的是包格式和 DTO。

**包格式（format 1）**，tar.gz 和 zip 的条目完全相同，都没有外壳目录：

1. `.tinyhost/export.json`：`api.ExportManifest`，2 空格缩进加换行。
2. `tinyhost.json`：由 `versions.manifest` 还原。`app` 写 App 当前的 slug（App 改过名时和 manifest 里的不同）；`title`、`data` 照抄，空的省略；2 空格缩进加换行。
3. 合并视图的文件，按路径字节序排序：App 包层中不在任何覆盖目录前缀下的文件（source `app`），加上各覆盖层的文件（source `overlay`）。选择规则和 `LookupVersionFile` 一致：对一个路径，第一个前缀匹配的覆盖目录决定它从哪一层取。
4. `.tinyhost/shadowed/<原路径>`，按原路径排序：App 包层中落在覆盖目录前缀下、因此不会被提供的文件（source `shadowed`）。

每个条目都是普通文件，mode 0644，mtime 取版本的 `created_at`，不写目录条目。tar 的长路径和非 ASCII 路径由 `archive/tar` 自动用 PAX；zip 用 Deflate，非 ASCII 名字由 `archive/zip` 自动标 UTF-8。

**`export.json`**（`api.ExportManifest`）：

```json
{
  "format": 1,
  "server_version": "0.3.0",
  "exported_at": 1796342400,
  "app": {"slug": "demo", "title": "报告", "visibility": "public", "main_url": "https://tinyhost.space/demo/"},
  "version": {"number": 3, "kind": "data", "data_dir": "data/", "message": "新数据", "created_by": "c_example", "created_at": 1796342000, "current": true},
  "overlays": [{"dir": "data/", "pushed_by": "c_example", "pushed_at": 1796342000}],
  "files": [
    {"path": "index.html", "size": 120, "sha256": "…64 位十六进制…", "source": "app"},
    {"path": "data/a.json", "size": 20, "sha256": "…", "source": "overlay"},
    {"path": "data/old.json", "size": 3, "sha256": "…", "source": "shadowed"}
  ]
}
```

- `version` 复用 `api.Version`（含可选的 `rollback_of`、`preview`）；`current` 是下载时它是否是主入口。
- `overlays` 复用 `api.Overlay`，空时为 `[]`。
- `files` 的顺序就是包里的条目顺序，不含 `tinyhost.json` 和 `export.json` 本身；shadowed 的 `path` 写原路径，包里的条目名是 `.tinyhost/shadowed/` 加原路径。
- 不放 App ID、token、会话、预览 token、操作记录、其他 App 的信息。

**`api.PullResult`**（T2 的 `tinyhost pull --json` 输出）：`app`（slug）、`version`、`kind`、`dir`（输出目录的绝对路径）、`files`（合并视图的文件数）、`size`（合并视图的总字节数）、`shadowed`（被盖住的文件数）。

### 逻辑变动

#### T1 核心：包格式、读写库、Agent 下载接口

**`internal/bundle/export.go`（新）**

- 常量：`ExportFormat = 1`、`ExportManifestPath = ".tinyhost/export.json"`、`ExportShadowedDir = ".tinyhost/shadowed/"`、`ExportManifestLimit = 16 << 20`；source 取值 `SourceApp`、`SourceOverlay`、`SourceShadowed`。
- `type ExportFile struct{ Path string; Size int64; SHA256 string; Source string }`（json：path、size、sha256、source）。`ExportEntryName(f)` 返回包里的条目名。
- `type ExportArchive struct{ Manifest, Tinyhost []byte; Files []ExportFile; ModTime time.Time }`，`Files` 按包内顺序排好。
- `WriteTarGz(w io.Writer, a ExportArchive, open func(sha256 string) (io.ReadCloser, error)) error`、`WriteZip(…)`：依次写 export.json、tinyhost.json、`Files`。每个 blob 用 `io.CopyN` 拷贝声明的大小，再确认没有多余字节，比对 SHA-256，任何不符都返回错误。写之前先用和读包相同的规则检查 `Files`（见下），`tinyhost.json`、`.tinyhost/` 下的路径直接报错，防止条目重名。
- 路径规则（写包和读包共用 `checkExportFile`）：和 `normalizePath` 一样拒绝空串、反斜杠、NUL、空段、`.`、`..`，另外拒绝隐藏路径和 `tinyhost.json`，但长度上限是 1024 而不是 512：覆盖层的文件路径是覆盖目录（最长 512）加包内路径（最长 512），用 512 会让合法版本下载不了。不接受 `./` 前缀，清单里的路径必须已是规范形式。
- `ReadExport(r io.Reader, sink func(name string, r io.Reader) error) (ExportContents, error)`，`ExportContents{Manifest []byte; Files []ExportFile}`：
  - 第一个条目必须是 `.tinyhost/export.json`，不超过 `ExportManifestLimit`；解析出 `format`（必须是 1）和 `files`。清单里每一项都要通过上面的路径规则；source 必须是三种之一；size 不能为负；同一个条目名不能出现两次；sha256 必须是 64 位小写十六进制。
  - 之后每个条目：只接受普通文件；名字必须和清单算出的条目名完全相同（或者是 `tinyhost.json`，最多 1MiB）；不能重复；`header.Size` 必须等于清单里的 size。交给 sink 的 reader 在读到末尾时比对 SHA-256，不符就返回错误而不是 EOF；sink 返回后把剩余字节读完再比对一次。
  - 读到 tar 结束后，再读到 gzip 流的末尾（尾部最多容忍 1MiB 填充），截断或 CRC 错误都返回错误。
  - 清单里有、包里没有的条目，以及缺少 `tinyhost.json`，都报错。
  - export.json 和 tinyhost.json 也交给 sink。sink 收到的内容在 `ReadExport` 返回 nil 之前都不可信，调用方要写到临时目录。
  - 不能复用 `Unpack`：它跳过点开头的路径、吞掉 `tinyhost.json`。

**`internal/store/export.go`（新）**

- `type Export struct{ App *App; Version *Version; Files []bundle.ExportFile }`。
- `func (s *Store) ExportVersion(app string, n int) (*Export, error)`：参数 app 是 ID。在 `s.write` 事务里 `activeApp` + `resolve`，然后用 `LayerFiles` 同样的查询把 App 包层和每个覆盖层的文件全部读进内存（每次查询的 rows 关闭后再发下一条）。分类：对每个路径，按 `v.Overlays` 的顺序找第一个前缀匹配的覆盖目录；App 包层的文件没匹配到就是 app，匹配到就是 shadowed；覆盖层的文件只有当选中的正是它自己那一层时才是 overlay（正常数据里总是如此；路径不在自己目录下的文件访问不到，也不导出）。合并视图按路径排序，shadowed 按路径排序，拼在后面。SHA256 取 `layer_files.blob`。

**`internal/server/export.go`（新）**

- `type versionExport struct{ appID, slug string; number int; archive bundle.ExportArchive }`。
- `func (s *Server) prepareExport(appID string, n int) (*versionExport, error)`：调 `Store.ExportVersion`，组装 `api.ExportManifest`（`server_version` 取 `version.Version`，`exported_at` 取 `s.now()`，`current` 用事务里读到的 App 判断）和还原的 tinyhost.json，`ModTime` 取版本 `created_at`。错误原样返回（`store.ErrAppNotFound`、`store.ErrVersionNotFound` 或其他），调用方据此在写响应头之前输出错误。
- `func (s *Server) sendExport(w http.ResponseWriter, r *http.Request, e *versionExport, format, actor string)`：format 是 `exportTarGz`（`"tar.gz"`）或 `exportZip`（`"zip"`）。设置 `Content-Type`（`application/gzip` / `application/zip`）和 `Content-Disposition: attachment; filename="<slug>-v<N>.<ext>"`。HEAD 到此返回，不打包、不记审计。GET 先记审计 `app.downloaded`（actor 由调用方给：Agent 是 client ID，后台是 `owner`；detail `{"version":N,"format":…}`），再流式写出。出错时记日志（客户端已断开的记 info，其他记 error），然后 `panic(http.ErrAbortHandler)`。
- `func (s *Server) downloadVersion(w, r)`：Agent 接口 `GET /_/api/v1/apps/{slug}/versions/{n}/archive`。检查顺序：Bearer（`s.auth`）→ App 存在且不在回收站，否则 404 `app_not_found` → 公开或 `created_by == client ID`，否则 403 `download_forbidden`，hint 请 Owner 在后台下载 → `{n}` 是 `current` 或不带前导零的正整数，否则 400 `bad_request` → `prepareExport`，`ErrVersionNotFound` 返回 404 `version_not_found`（current 且无主入口时文案写「还没有主入口版本」），`ErrAppNotFound` 返回 404 `app_not_found` → `sendExport(…, exportTarGz, client ID)`。不持有 `s.lifecycle`。
- `internal/server/server.go` 只加这一条路由。

**`internal/api/api.go`**：新增 `ExportManifest`、`ExportApp{Slug, Title, Visibility, MainURL}`、`PullResult`。

**`docs/json-output.md`**：HTTP API 表加下载接口；新增「版本下载」一节写参数、权限、错误码、响应头、包格式和 export.json；CLI 表加 `pull` → `PullResult`；错误码表加 `download_forbidden`。

#### T2 CLI `tinyhost pull` 与 SKILL.md

- `internal/cli` 新命令 `pull <slug> [vN] [--out 目录]`，注册方式同其他命令。vN 的解析复用 rollback/promote 的规则；省略时请求 `current`。
- 请求下载接口时不能走 `context.request`（它把响应当 JSON 解析，超时 2 分钟）：要单独的 GET，成功时流式交给 `bundle.ReadExport`，非 2xx 时按现有方式解析 `api.Error`（退出码规则不变，401 → 3）。超时要按读空闲计算而不是整体 2 分钟；GET 的网关错误重试可以沿用（重试从头下载）。
- 输出目录默认是 `./<slug>-v<N>`，N 从 export.json 得到（`current` 时请求前不知道）。做法：先解到目标父目录下的临时目录（同一文件系统），`ReadExport` 成功后再 `rename` 成最终目录；失败删除临时目录。最终目录已存在且非空时报 `usage` 或 `cli_error`，不覆盖。sink 写文件时自己再确认目标在临时目录内（防御），0644 / 0755。
- 大小写不敏感的文件系统（macOS 默认）上，`A.html` 和 `a.html` 会互相覆盖：发现重名（按 `strings.ToLower` 比较）时报错，不静默丢文件。
- 成功输出 `api.PullResult`；文本模式写一行摘要，有 shadowed 时提示它们在 `.tinyhost/shadowed/`。
- golden 快照加 `pull` 的成功和代表性错误（403、404）。
- `skill/SKILL.md`：命令列表和说明加 `pull`，写清权限（公开或自己创建的）、`.tinyhost/` 的含义、解开后可以直接 `deploy` 回去。

#### T3 后台版本下载（zip）

- `admin.go`：`adminHandler` 注册 `GET /apps/{slug}/versions/{n}/download`。
- handler：`consoleFindApp`（HTML 404）→ `{n}` 是正整数（可用 `parseExportVersion`，再拒绝它返回的 0，即 `current`），否则 `adminError` 400 → `prepareExport`，`ErrVersionNotFound` / `ErrAppNotFound` 用 `adminError` 404 → `sendExport(w, r, e, exportZip, "owner")`。后台不检查可见性和创建者。
- `app.html` 版本表每行加「下载」链接（`href="/apps/<slug>/versions/<N>/download"`，带 `download` 属性），`VersionRow` 只增字段（如 `DownloadURL`）。
- `shared.html` 的 `action` 模板加 `app.downloaded` → 「下载版本」；操作记录页显示 detail 里的版本和格式（按现有渲染方式）。
- 不改 `internal/notify`；`cmd/tinyhost-server/notify.go` 对未知事件的默认分支已经能处理（只在用户手动把它加进 `TINYHOST_NOTIFY_EVENTS` 时才会用到）。

#### T4 收尾

- `README.md`：Agent 命令和 Owner 后台各加一句下载。
- `AGENTS.md` 代码地图：`internal/bundle/export.go`、`internal/store/export.go`、`internal/server/export.go` 各一两句（不变量：发送期间不持锁、不碰数据库；HEAD 不打包；Agent 只能下载公开或自建 App）。
- `kb/sessions/2026-12-04-th-version-download.md` 总结，含后台的「页面清单增量」。
- 全量 `go test ./...`、`go vet ./...`、gofmt 检查；本地实机验收（见下）。

### 实施步骤

- [x] 1. T1 bundle：先写 `export_test.go`（写包往返、ReadExport 的各种拒绝、blob 不符时写包失败），再实现 `export.go`。
- [x] 2. T1 store：先写差分测试，再实现 `ExportVersion`。
- [x] 3. T1 server/api/docs：先写接口和 helper 的行为测试，再实现 `export.go`、路由、DTO，更新 `docs/json-output.md`。跑 `go test ./internal/bundle ./internal/store ./internal/server`，提交。
- [ ] 4. T2 CLI `pull`、golden、`SKILL.md`。
- [ ] 5. T3 后台路由、版本表下载链接、操作记录文案，重新 build `tinyhost-server` 后本地验收。
- [ ] 6. T4 README、AGENTS.md、session 总结，全量检查，提交。
- [ ] 7. 发版和上线：问过用户后另行安排。

### 测试与验证

测试名写成行为句子，函数上方加 `// Behavior:`。

| 验收标准 | 自动测试 |
|---|---|
| 1、3 | store 差分测试：固定 seed 随机生成 App 包层和若干不嵌套的覆盖目录（包括和覆盖目录同前缀但不在目录下的路径，如 `data` 与 `database.json`，以及不在自己目录下的覆盖层文件），每个合并视图文件都等于 `LookupVersionFile` 选中的 blob，所有能被 `LookupVersionFile` 找到的路径都在合并视图里，被盖住的 App 包文件全部进 shadowed，顺序符合格式 |
| 1、4 | server 往返：本地目录（嵌套、中文名、超过 100 字节的路径、空文件、tinyhost.json、`.DS_Store`、`node_modules/`）`Pack` → 发布 → 推覆盖目录 → 下载 tar.gz → `ReadExport`，合并视图和原目录（去掉被排除的和被覆盖的）一致，覆盖目录是新数据，旧文件在 shadowed，tinyhost.json 字节一致；zip 经 `UnpackZip` 得到合并视图，`.tinyhost/` 进 Skipped |
| 2 | server：`current` 返回主入口版本；promote 到旧版本后 `current` 跟着变；未发布 App 的 `current` 返回 404 `version_not_found` |
| 5 | server：公开 App 任何 Agent 都能下载；私有 App 创建者能下载，其他 Agent 403 `download_forbidden`；Owner 建的私有 App，Agent 403；`server_test.go` 里「token 读不到私有内容」的测试照常通过 |
| 6 | server：回收站里的 App 404 `app_not_found`；不存在的版本、被 GC 清掉的数据版本 404 `version_not_found`；`{n}` 为 `0`、`-1`、`01`、`v1`、`abc` 返回 400 |
| 7 | bundle：ReadExport 拒绝缺少 export.json、export.json 不在第一位、超过上限、format 不对、路径穿越（清单和条目名两种）、隐藏路径、非普通条目（符号链接、目录）、重复条目、清单外条目、缺失条目、缺 tinyhost.json、size 不符、sha256 不符、gzip 截断；sink 读到被篡改的内容时 Read 返回错误。server：发送途中 blob 被删或内容被改，客户端读响应出错或 ReadExport 失败，不会得到通过校验的包 |
| 8 | T3：后台下载 zip 的内容和 Agent 下载的一致；无会话 401；Origin 不影响 GET |
| 9 | server：下载后 `Events` 有 actor 为 client ID、action `app.downloaded`、detail `{"version":N,"format":"tar.gz"}` 的记录，`OnEvent` 收到；HEAD 返回 200 和下载头，没有 body，不记审计，blob 缺失也不影响（证明没有打包） |
| 10 | server：export.json 只有约定的字段；包里不含 token、预览 token |
| 11 | 现有测试全部不改且通过 |

**本地实机验收**（T4，服务端 `--insecure-cookies`，apps `localhost:3471`，admin `admin.localhost:3471`）：用 CLI 对一个带覆盖目录的公开 App 和一个自己的私有 App 各 `pull` 一次，`diff -r` 对比用 curl 逐个取回的文件；对别人的私有 App `pull` 看到 403 提示；在后台版本表点下载，解开 zip 和 CLI 结果对比；操作记录里看到两条「下载版本」。证据放 `tmp/2026-12-04-version-download/`。

### 风险与待定

- **大版本的内存**：准备阶段把所有文件的元数据读进内存，每个文件约几百字节，十万个文件也只有几十 MB，可以接受；内容本身是流式的。
- **CLI 侧没有总大小上限**：恶意服务器可以在清单里声明很大的文件。CLI 只会连用户配置的服务器，暂不设上限；需要时在 T2 里按清单总和预先检查磁盘空间。
- **慢下载与 GC**：发送期间不持锁，GC 可能删掉一个刚被清理的旧数据版本的 blob（blob 至少要一小时没被引用才会删），这次下载会失败，客户端看到错误后重试即可。主入口版本和 App 包版本不会被 GC。
- **大小写不敏感的文件系统**：服务端允许 `A.html` 和 `a.html` 共存，解到 macOS 上会冲突，由 T2 检测并报错。
- **export.json 上限 16MiB**：按每个文件 700 字节估算约两万个文件。单个版本的文件数是 App 包上限加上每个覆盖目录的上限，正常远小于这个数。
