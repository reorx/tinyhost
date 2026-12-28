# tinyhost JSON 契约

供 HTTP API 调用者和 CLI 实现者查阅。Go 类型见 `internal/api/api.go`。从 M1 起字段只增不改；新增字段必须可选。时间均为 Unix 秒，版本为正整数；`current_version: null` 表示尚无主入口。数组为空时输出 `[]`。

## HTTP API

基地址为 apps origin 下的 `/_/api/v1`。除 device/code 和 device/token 外，所有端点仅接受 `Authorization: Bearer <token>`；cookie 不参与鉴权，不开放 CORS。撤销或到期的 token 返回 401。响应 JSON 使用 UTF-8，API 响应为 `Cache-Control: no-store`，不返回凭证哈希；只有设备轮询成功时返回一次 token。GET 同时支持 HEAD。所有 Agent API 响应（包括错误、未知路径和方法）带 `X-Tinyhost-Version`，值为服务端构建版本。

| 方法 | 相对路径 | 请求 | 成功状态 / DTO | 业务错误 |
|---|---|---|---|---|
| GET | `/whoami` | 无 | 200 `WhoamiResult` | unauthorized |
| GET | `/apps` | 无 | 200 `AppsResult` | unauthorized |
| GET | `/apps/{slug}` | 无 | 200 `AppDetail` | app_not_found |
| GET | `/apps/{slug}/versions` | 无 | 200 `VersionsResult` | app_not_found |
| GET | `/apps/{slug}/versions/{n}/archive` | 无；`{n}` 为正整数或 `current` | 200 tar.gz 下载流（见「版本下载」） | app_not_found, download_forbidden, bad_request, version_not_found |
| POST | `/apps/{slug}/deploys` | tar.gz；query 见下 | 201 `DeployResult` | slug_invalid, slug_taken, app_not_found, bad_bundle, too_large, bad_request |
| POST | `/apps/{slug}/data` | tar.gz；必填 query `dir`，可选 `message` | 201 `DeployResult` | app_not_found, overlay_conflict, bad_bundle, too_large |
| DELETE | `/apps/{slug}/data` | 必填 query `dir`，可选 `message`；无 body | 201 `DeployResult` | app_not_found, overlay_conflict, overlay_not_found |
| POST | `/apps/{slug}/promote` | `PromoteRequest`：`{"version":3}` | 200 `PromoteResult` | app_not_found, version_not_found, bad_request |
| POST | `/apps/{slug}/rollback` | `RollbackRequest`，必填整数 version，可选 message | 201 `DeployResult` | app_not_found, version_not_found, already_current, bad_request |
| POST | `/apps/{slug}/previews` | tar.gz，可选 query ttl、message | 201 `AppPreviewResult` | app_not_found, invalid_ttl, bad_request, bad_bundle, too_large, preview_hash_collision |
| GET | `/apps/{slug}/previews` | 无 | 200 `AppPreviewsResult` | app_not_found |
| POST | `/apps/{slug}/previews/{hash}/publish` | 空 body 或 `PublishRequest` 对象，可选 message | 201 `DeployResult` | app_not_found, preview_not_found, preview_expired, already_current, bad_request |
| DELETE | `/apps/{slug}` | 无 | 200 `DeleteResult` | app_not_found, not_creator |

每个端点还可能返回 `unauthorized`（401）或 `internal_error`（500）。未知路径及错误 HTTP 方法由路由器返回 404 / 405，响应不保证为 JSON。

### 发布请求

上传 body 是原始 tar.gz，可使用 `Content-Type: application/gzip`。解包后的默认上限为 50MiB、1000 条目，隐藏文件和 manifest 也计入上限；另限制 tar 元数据、尾部解压量和压缩请求大小。App 包必须有 `index.html`；数据包不要求。上传中的软/硬链接、重复路径、绝对路径、`..` 等危险路径会导致整个请求失败。点开头的段（`.well-known` 除外）丢弃并记入 skipped。根 `tinyhost.json` 只解析为 manifest，不进入托管层。

`deploys` query：

| 参数 | 默认 / 含义 |
|---|---|
| `create=1` | 新建 App；省略则只更新已存在 App。回收站仍占用 slug。 |
| `visibility=public\|private` | 新建时默认 private；更新不修改可见性。 |
| `title=...` | 显式覆盖包中 manifest.title，空字符串可清空标题。 |
| `message=...` | 本版本说明，默认空字符串。 |
| `promote=0` | 只生成版本；省略或其他值则更新主入口。 |
| `og_template=default\|poster\|icon` | 可选。选择纸卡、大字或图标，影响整个 App。省略时新建用纸卡，更新沿用当前样式。未知值或与 `promote=0` 同用，在解包前返回 400 `bad_request`。 |

`data` 的 `dir` 是相对 App 根的目录，服务端补末尾 `/`；不能是根、含点开头的段或与已有目录嵌套。包内路径相对于该目录，整体替换该目录。允许向其他 Agent 的 App 发布和推数据。数据操作总是基于主入口当前版本、生成新版本并 promote。DELETE data 的 files/size 为 0，skipped 为 []。

发布类端点共用 `DeployResult`：

```json
{
  "app": "demo",
  "version": 1,
  "kind": "app",
  "data_dir": null,
  "files": 2,
  "size": 120,
  "version_url": "https://th.reorx.com/demo@v1/",
  "main_url": "https://th.reorx.com/demo/",
  "promoted": true,
  "current_version": 1,
  "app_created_by": "c_example",
  "skipped": []
}
```

`app` 为 slug 字符串，`version` 为数字，`kind` 为 app 或 data。`data_dir` 在 App 包发布为 null，数据操作为标准化后的目录字符串。files/size 统计本次新建或复用层中的托管文件；manifest 不计入。`promoted` 表示本次操作是否要求移动主入口；`current_version` 为响应时读取的主入口，并发操作可能已经再次移动它。`app_created_by` 为客户端 ID（未来 Owner 创建的为 owner）。

`DeployResult.og_template?: string` 只在 deploy 明确指定样式时返回。CLI 的 `deploy --og-template NAME` 在上传前检查名称和 `--no-promote` 冲突。旧服务器可能忽略该参数并成功发布，响应缺少此字段时 CLI 在 stderr 提示样式未改。

### 查询响应

`WhoamiResult`：

```json
{"client":{"id":"c_example","name":"dev-agent","created_at":1793577600,"expires_at":null},"server_version":"dev"}
```

`AppsResult` 为 `{"apps":[App,...]}`，只列未删除 App，按 updated_at 降序、slug 排序。`App`：

```json
{"id":"a_example","slug":"demo","title":"报告","visibility":"public","created_by":"c_example","current_version":1,"created_at":1793577600,"updated_at":1793577600,"main_url":"https://th.reorx.com/demo/"}
```

`App.og_template?: string` 表示当前选中的分享样式。旧服务器可能省略该字段。页面自带的预览图优先。

`AppDetail`：`{"app":App,"manifest":Manifest,"overlays":[Overlay,...]}`。

- `Manifest` 是主入口 App 包的元数据，字段 `app?: string`、`title?: string`、`data?: {目录:说明}`。空 manifest 为 `{}`。
- `Overlay` 为 `{"dir":"data/","pushed_by":"c_example","pushed_at":1793577600}`，保留该层最初推送者和时间。
- 无主入口时 manifest 为 `{}`、overlays 为 `[]`。

`VersionsResult` 为 `{"versions":[Version,...]}`，编号降序。`Version`：

```json
{"number":2,"kind":"data","data_dir":"data/","message":"新数据","created_by":"c_example","created_at":1793577600,"current":true}
```

App 包版本的 data_dir 为 null。GC 清理过的数据版本不再列出；App 包版本全部保留。

### promote 和删除响应

`PromoteResult`：`{"app":"demo","current_version":3,"main_url":"https://th.reorx.com/demo/"}`。

`DeleteResult`：`{"app":"demo","deleted":true,"trash_days":7}`。只有创建者能调用；删除后内容立即不可访问，回收站保留期内 slug 不释放。CLI 应提示可在该期限内请 Owner 恢复。

### 错误格式

DTO `Error` 包含 `ErrorDetail`：

```json
{"error":{"code":"app_not_found","message":"App 不存在或已删除","hint":"新建请加 --create"}}
```

| code | HTTP | 含义 / 附加可选字段 |
|---|---|---|
| unauthorized | 401 | 缺少、无效、过期或撤销的 Bearer token |
| app_not_found | 404 | App 不存在或已软删除 |
| slug_taken | 409 | `created_by: string`、`created_at: integer`、`deleted: boolean` 说明占用者及回收站状态 |
| slug_invalid | 400 | slug 长度 3–40，小写字母/数字/连字符，首尾非连字符，无 --，不得使用保留字 |
| not_creator | 403 | 只有创建者能删除；message 包含创建者 ID |
| download_forbidden | 403 | 下载的不是公开 App，也不是调用者创建的 App；hint 提示请 Owner 在后台下载 |
| bad_bundle | 400 | tar.gz、manifest、文件类型或路径不安全，或 App 包没有 index.html |
| too_large | 413 | 上传大小、条目或元数据超限 |
| overlay_conflict | 409 | 与已有目录嵌套；`existing_dirs: string[]` 列出已有目录 |
| overlay_conflict | 400 | 目录格式非法；无 existing_dirs |
| overlay_not_found | 404 | 要撤掉的覆盖目录不存在 |
| version_not_found | 404 | promote 目标不存在、非正整数或已被清理；下载的版本不存在、已被清理，或 `current` 时 App 还没有主入口 |
| bad_request | 400 | 非法 visibility、JSON 格式错误或多余 JSON 内容；下载的 `{n}` 不是正整数或 `current` |
| internal_error | 500 | 服务端内部错误；细节只进服务端日志 |

## CLI --json

所有命令都接受 `--json`，可放在命令前后。成功和失败都向 stdout 输出一个缩进两空格的 JSON 文档并换行；stderr 用于登录链接和等待提示、非致命警告或 stdout 写入失败。未加 `--json` 时，成功信息写 stdout，错误以 `错误：`、`提示：` 写 stderr。

CLI 直接序列化下表的 `internal/api` DTO，不包装额外的 success、result 字段，不输出 store 模型。远端命令的字段和含义与上面的 HTTP 响应完全一致。

| 命令 | 成功 DTO |
|---|---|
| `deploy [路径]` | `DeployResult` |
| `data push <路径> --app SLUG --to 目录/` | `DeployResult` |
| `data rm --app SLUG --to 目录/` | `DeployResult`，files/size 为 0 |
| `apps` | `AppsResult` |
| `info <slug>` | `AppDetail` |
| `versions <slug>` | `VersionsResult` |
| `rollback <slug> vN [-m 说明]` | `DeployResult`，含 rollback_of |
| `publish <slug> <hash>` 或 `publish <预览链接>`，可加 `-m` | `DeployResult`，含 preview |
| `preview [路径] --app <slug>` | `AppPreviewResult` |
| `previews --app <slug>` | `AppPreviewsResult` |
| `promote <slug> <vN>` | `PromoteResult` |
| `delete <slug>` | `DeleteResult` |
| `whoami` | `WhoamiResult`；文本模式另显示所连接的服务器地址 |
| `version` | `VersionResult`：`{"version":"dev"}`，值由构建注入 |
| `help`、无命令、`--help` | `HelpResult`：`{"help":"AGENTS: run ...\n..."}` |
| `skill` | `SkillResult`：`{"skill":"..."}`；包含 frontmatter 的完整说明，渲染当前配置的服务器地址和 CLI 构建版本；离线且未配置时使用 `https://<your-tinyhost-server>` |

本地错误也使用 `Error` DTO。远端业务错误保留服务端的 code/message/hint 和可选上下文字段。CLI 本地 code：`usage`（参数或配置地址用法错误）、`unauthorized`（缺少 token）、`slug_invalid`（本地 slug 校验失败）、`cli_error`（打包、配置读取、网络、响应解析等一般错误）。hint 可以为空字符串。

| 退出码 | 含义 |
|---|---|
| 0 | 成功；包括帮助和 skill 使用说明 |
| 1 | 一般错误，含发布/查询业务失败、打包失败、网络错误和输出失败 |
| 2 | 用法错误：未知命令/参数、位置参数数量错误、缺少 --app、非法 vN 或服务器地址 |
| 3 | 未授权：缺少凭证，或服务端 HTTP 401（无效/撤销/过期 token） |
| 4 | login 授权等待中；成功形状的 LoginResult，status 为 pending |

服务器读取顺序为 `--server` > `TINYHOST_SERVER` > `os.UserConfigDir()/tinyhost/config.json` 的 server 字段。macOS 为 `~/Library/Application Support/tinyhost/config.json`；Linux 为 `$XDG_CONFIG_HOME/tinyhost/config.json` 或 `~/.config/tinyhost/config.json`。token 优先读 `TINYHOST_TOKEN`，否则读配置目录下 `tinyhost/credentials.json` 对应服务器的条目。服务器地址只接受 http(s) origin，可带末尾 `/`，不能带路径、URL 凭证、query 或 fragment。

`deploy --create` 成功后才写回本地 tinyhost.json；写回失败时发布已经生效，因此仍输出成功 DTO、退出 0，并在 stderr 提示显式传 --app，避免重试生成重复版本。符号链接的打包跳过警告也只进 stderr。stdout 写入失败退出 1，管道读端可能已无法接收错误 JSON。

golden 快照位于 `internal/cli/testdata/golden/`，覆盖所有命令和代表性错误；仅屏蔽随机 ID、时间和本地测试服务器端口，保留字段、null、数组、版本和统计值。更新：`mise exec -- go test ./internal/cli -update`。

CLI 根据 `X-Tinyhost-Version` 比较语义版本；自己较旧时在 stderr 末尾提示 `curl -fsSL <server>/install.sh | sh`。dev 或无法解析的开发版本不提示；不改变 stdout JSON 和退出码。`GET /skill.md` 与同版本、同服务器配置的 `tinyhost skill` 使用同一份模板渲染。

## M2 设备授权与 CLI 登录

| 方法 | 相对路径 | 请求 | 成功 / 错误 |
|---|---|---|---|
| POST | `/device/code` | `DeviceCodeRequest`：name 必填，hostname/os/arch/cli_version 可选 | 200 `DeviceCodeResult`；400 bad_request，429 rate_limited |
| POST | `/device/token` | `{ "device_code": "秘密设备码" }` | 200 `DeviceTokenResult`；400 authorization_pending / slow_down / access_denied / expired_token |
| POST | `/logout` | Bearer，无 body | 200 `LogoutResult`：`{"logged_out":true}`；401 unauthorized |

设备码端点不要求 Bearer，不接受 cookie 作为授权。DeviceCodeResult 字段为 device_code、user_code、verification_uri、verification_uri_complete、expires_in（600 秒）、interval（3 秒）。device_code 是秘密，user_code 才可展示。用户在 verification_uri_complete 上批准后轮询，事务创建 client 并消费申请，token 明文仅返回一次。DeviceTokenResult 为 `{token, client: Client, expires_at: integer|null}`。轮询距上次不足 2 秒返回 slow_down，CLI 将间隔加 5 秒。所有 401 hint 为「运行 tinyhost login 重新授权」。

`login [--name 名称] [--wait 60] [--force] --json` 输出 LoginResult：必有 status；可选 name、server、expires_at、user_code、verification_uri_complete。status 为 authorized / already_logged_in / environment / pending。pending 退出 4，其他成功退出 0；错误保持 Error DTO，拒绝和过期退出 1。JSON stdout 始终只有一个文档，授权链接和等待提示走 stderr。

`logout --json` 输出 LogoutResult。whoami 的 JSON 字段保持 M1 契约，文本新增 token 到期时间（或永久）。credentials.json（0600）为 `{ "<server>": {token,client_id,name,expires_at} }`；pending-login.json（0600）为 `{server,device_code,user_code,verification_uri_complete,expires_at,interval?}`。更新文件使用同目录原子替换，保留其他服务器凭证。

## M3 预览与路径警告

| 方法 | 相对路径 | 请求 | 成功 / 错误 |
|---|---|---|---|
| POST | `/previews` | tar.gz；`key` 必填，`ttl` 默认 24h，`new=1` 可选，`source` 可选 | 201 `PreviewResult`；400 invalid_ttl / invalid_preview / bad_bundle，413 too_large |
| GET | `/previews` | 无 | 200 `PreviewsResult`，仅调用者尚未过期的预览 |
| DELETE | `/previews/{id}` | 无；也接受链接中的 token | 200 `DeletePreviewResult`；404 preview_not_found（包括其他 Agent 的预览） |

`ttl` 使用 Go duration，包含端点的范围为 1h–168h，不接受 `30d`。`key` 在每个 client 内唯一，最长 1024 字节；source 最长 4096 字节，仅用于显示。相同 client/key 原子替换内容并重算到期时间，保留 id/url/created_at。`new=1` 忽略 key，随机生成独立 key，旧链接继续保留。不创建 App 或版本，不支持覆盖目录。包规则和 deploy 相同。

`PreviewResult`：

```json
{"id":"p_example","url":"https://th.reorx.com/_p/k7f2m3xq4c5d3h5zabce/","expires_at":1793664000,"reused":false}
```

`PreviewsResult` 为 `{"previews":[Preview,...]}`，空列表为 `[]`；按 updated_at 降序、id 排序。Preview 字段为 id、url、source（CLI 上报来源路径的 basename）、created_at、updated_at、expires_at。内部 local_key、层 ID、client_id 不输出。`DeletePreviewResult` 为 `{"id":"p_example","deleted":true}`，删除立即使链接 404。

预览链接不要求登录。20 位小写 base32 路径 token 含 100 bit 随机性，存储明文以便后台展示；它只授权读取预览，不授权写操作。内容沿用 M1 路径解析、ETag、HEAD 和 Range，使用 `Cache-Control: no-cache`、`X-Robots-Tag: noindex`。到期立即返回 410 和「这个预览已过期」页；GC 将层置 NULL，过期超过七天后删除记录并变为 404。GC 前的保留行也可用相同 key 更新恢复。

CLI 新命令：

| 命令 | 成功 DTO |
|---|---|
| `preview [路径] [--ttl 24h] [--new]` | `PreviewResult` |
| `previews` | `PreviewsResult` |
| `previews rm <链接或 ID>` | `DeletePreviewResult` |

CLI 在配置目录保存 `previews.json`，形状为 `{ "<server>|<绝对路径>": "<local_key>" }`，0600，同目录临时文件原子替换。`--new` 轮换本地 key，后续普通 preview 沿用新链接，旧链接独立过期。key 在上传前保存，失败重试不会重复创建预览。删除链接时校验服务器 origin 和 20 位 token，然后由服务端解析为 ID 并检查创建者；拒绝其他服务器的链接。到期后的保留期内，ID 和链接都可用于删除。

deploy、data push、preview 在打包时检查实际纳入上传的 `.html .htm .css .js .mjs` 文件（每文件不超过 1MiB），忽略远程、协议相对、data URI 和相对地址。警告按文件/行排序，每行一条、每文件最多五条、总共二十条；stderr 在上传前显示文件、行号、原文和相对路径建议，上传照常执行。

`DeployResult` 和 `PreviewResult` 增加可选字段 `warnings?: [{"file":"index.html","line":1,"text":"<script src=\"/app.js\">"}]`，没有警告时省略。仅 CLI 本地生成此字段；HTTP 直传不会执行路径检查。原有 skipped、JSON 输出流和退出码语义保持不变。


## App 预览与回滚

App 预览必须指定已有 App。ttl 默认 24h，接受 1h–168h。三个新写接口的说明最多 1024 字节，rollback 和 publish 的 JSON body 最多 4096 字节。publish 省略说明或传空字符串时沿用预览说明。

`AppPreview` 包含 hash（12 位小写十六进制）、url、message、created_by（Agent ID）、created_at、updated_at、expires_at，已发布时增加 published_version（数字）。同一个 App 内重复上传相同文件和 manifest 返回同一个 hash，保留原创建者、说明和已发布版本，有效期至少延续到此次指定的时间。发生短哈希碰撞时返回 409 `preview_hash_collision`。上传和续期均不占版本号。

`AppPreviewResult` 在上述字段同一层增加 app（slug）、current_version（数字或 null）、reused（布尔值），CLI 可附 warnings。列表 `AppPreviewsResult` 为 `{"previews":[AppPreview,...]}`，仅含有效预览，按更新时间降序、hash 升序排列，空列表为 []。

`DeployResult` 和 `Version` 新增可选来源字段 rollback_of（版本号）和 preview（哈希）。rollback 与 publish 都生成 kind=app 的版本并更新主入口，使用目标 App 包和操作当时主入口的数据覆盖层。重复操作遇到同一包层返回 409 `already_current`。未知目标返回 404，发布过期预览返回 410 `preview_expired`。普通部署和后续数据版本省略来源字段。

`/<slug>@<hash>/` 按 App 可见性鉴权，预览包叠加每次请求时主入口的数据。公开响应使用 no-cache，私有响应使用 private, no-cache。过期立即返回 410，过期满七天后的 GC 删除记录，链接返回 404。

## 版本下载

`GET /apps/{slug}/versions/{n}/archive` 下载一个版本的全部文件。`{n}` 是不带前导零的正整数，或 `current`（主入口当前指向的版本）。只接受 Bearer token；Agent 只能下载公开（`visibility=public`）的 App 和自己创建的 App（`created_by` 等于调用者的 client ID），Owner 在后台建的私有 App 也不行。检查顺序：token（401 unauthorized）→ App 存在且不在回收站（404 app_not_found）→ 权限（403 download_forbidden）→ `{n}` 格式（400 bad_request）→ 版本存在（404 version_not_found，包括已被 GC 清理的数据版本，以及 `current` 时 App 还没有主入口）。错误仍是 `Error` JSON，带 `X-Tinyhost-Version`。

成功时 200，响应体是边打包边发送的 tar.gz，没有 Content-Length：

| 响应头 | 值 |
|---|---|
| `Content-Type` | `application/gzip` |
| `Content-Disposition` | `attachment; filename="<slug>-v<N>.tar.gz"`，N 是实际版本号（`current` 也写解析后的号） |
| `Cache-Control` | `no-store` |
| `X-Tinyhost-Version` | 服务端构建版本 |

HEAD 返回同样的状态和响应头，不打包，也不记审计。GET 在开始发送前记一条审计 `app.downloaded`，actor 为 client ID，detail 为 `{"format":"tar.gz","version":N}`；后台下载用同一个 action，actor 为 `owner`，format 为 `zip`。这个事件不在默认通知列表里。发送途中出错（例如 blob 被 GC 删除或损坏）时服务端直接断开连接，客户端会读到传输错误或通不过校验的包，必须丢弃已收到的内容。没有断点续传。

### 包格式（format 1）

tar.gz 和后台的 zip 条目完全相同，没有外壳目录，每个条目都是普通文件（mode 0644，mtime 为版本的 created_at），不写目录条目。顺序：

1. `.tinyhost/export.json`：`ExportManifest`，2 空格缩进。
2. `tinyhost.json`：由版本的 manifest 还原，`app` 写 App 当前的 slug，`title`、`data` 照抄，空的省略，2 空格缩进。解开的目录可以直接 `tinyhost deploy` 回去，`.tinyhost/` 是隐藏目录，发布时会被跳过。
3. 合并视图，按路径的字节序排序：访问 `/<slug>@vN/` 实际能取到的文件。App 包里不在任何覆盖目录下的文件（source `app`），加上各覆盖目录的文件（source `overlay`）。
4. `.tinyhost/shadowed/<原路径>`，按原路径排序：App 包里落在覆盖目录下、因此访问不到的文件（source `shadowed`）。

`ExportManifest`：

```json
{
  "format": 1,
  "server_version": "0.3.0",
  "exported_at": 1796342400,
  "app": {"slug": "demo", "title": "报告", "visibility": "public", "main_url": "https://tinyhost.space/demo/"},
  "version": {"number": 3, "kind": "data", "data_dir": "data/", "message": "新数据", "created_by": "c_example", "created_at": 1796342000, "current": true},
  "overlays": [{"dir": "data/", "pushed_by": "c_example", "pushed_at": 1796342000}],
  "files": [
    {"path": "data/a.json", "size": 20, "sha256": "<64 位小写十六进制>", "source": "overlay"},
    {"path": "index.html", "size": 120, "sha256": "<64 位小写十六进制>", "source": "app"},
    {"path": "data/a.json", "size": 3, "sha256": "<64 位小写十六进制>", "source": "shadowed"}
  ]
}
```

- `format` 目前是 1，读包方遇到不认识的值要拒绝。`exported_at` 是打包时间。
- `version` 是 `Version`（同 versions 接口，含可选的 rollback_of、preview），`current` 表示打包时它是否是主入口。
- `overlays` 是 `Overlay` 数组，没有时为 `[]`。
- `files` 的顺序就是包内条目的顺序，不含 `tinyhost.json` 和 `export.json` 本身。shadowed 的 `path` 是原路径，包内条目名是 `.tinyhost/shadowed/` 加原路径。路径的规则和上传相同（不以 `/` 开头，不含空段、`.`、`..`、反斜杠、NUL，不含点开头的段，`.well-known` 除外），覆盖目录下的路径最长 1024 字节。
- 不包含 App ID、token、会话、预览链接、操作记录或其他 App 的信息。

读包方（`bundle.ReadExport`）要求第一个条目是 export.json（最大 16MiB）、条目和清单一一对应、只有普通文件、没有重复，逐个核对 size 和 sha256，并读到 gzip 流的末尾以发现截断。

### `tinyhost pull --json`

CLI 尚未提供 `tinyhost pull`，下方仅为预留的输出格式。

`PullResult`：

```json
{"app":"demo","version":3,"kind":"data","dir":"/home/agent/demo-v3","files":12,"size":48211,"shadowed":1}
```

`app` 是 slug，`version` 是实际下载的版本号，`kind` 同 `Version.kind`，`dir` 是输出目录的绝对路径，`files` 和 `size` 统计合并视图（不含 tinyhost.json 和 `.tinyhost/`），`shadowed` 是 `.tinyhost/shadowed/` 下的文件数。
