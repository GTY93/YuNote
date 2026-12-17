# YuNote · 宇见便签

> 一个链接，一张纯文本便签。电脑粘贴文字，手机打开链接继续编辑，或设为他人只读。打开即写，离开前明确知道是否保存成功。

版本：**1.0.0-alpha.2**（见 `VERSION`）  
建议仓库：`GTY93/YuNote`　镜像：`ghcr.io/gty93/yunote:1.0.0-alpha.2`　正式域名：`https://n.wiu.us`

![YuNote 桌面端浅色](docs/screenshots/desktop-1440-light.png)

## 自定义地址

访问 https://n.wiu.us/kk 即可编辑。支持 2–32 位小写英文字母或数字，保留 api。首次成功保存者获得管理权，打开空页不会预留地址。短地址容易被猜到，私密内容请在输入前开启查看和编辑加锁。已删除或过期的地址不复用。首页继续生成随机地址。

## 特性

- **打开就是编辑器**：无欢迎页、侧栏、卡片或页脚；顶部细工具栏 + 960px 居中纯文本 `textarea`，长文自然滚动，底部低调显示字符数。
- **自动保存**：停顿 700ms 提交，持续输入约 5 秒也会落盘；`Ctrl/Cmd+S` 立即保存；中文输入法合成期间不提交半成品。
- **状态透明**：`未保存 / 保存中 / 已保存 / 离线·未同步 / 保存失败·重试 / 版本冲突`，只有服务端确认写入才显示「已保存」。
- **三种权限**：无密码 / 仅编辑加锁 / 查看和编辑加锁；锁图标三态区分，支持修改密码、取消保护、手动重新锁定。
- **创建者与恢复码**：创建者凭据是独立随机值，数据库只存摘要并通过 HttpOnly Cookie 关联会话；首次设密展示一次性恢复码，可在另一设备恢复管理身份并轮换旧码。
- **创建即防抢占**：`/` 只分配短码与短期签名创建凭据（绑定当前浏览器），首次保存非空正文或设置保护时才原子写入；空白访问不产生记录。
- **冲突不静默覆盖**：每次写入携带 `revision`，服务端事务内比较，冲突返回 409 并保留双方内容（下载本地副本 / 加载云端 / 确认覆盖）。
- **品牌资源**：沿用 `brand/YuNote.png` 作为唯一母版，本地打包透明标志、favicon、180px Apple Touch Icon、192/512px 图标。
- **浅色 / 深色 / 跟随系统**：首屏无闪烁；桌面 1440px、手机 390px、窄屏 320px 均已适配，移动端密码弹窗为底部面板。
- **单二进制部署**：Vue 3 前端编译后嵌入 Go 二进制，SQLite WAL 存储，无需外部数据库、Redis 或 Node 运行时。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 前端 | Vue 3 + TypeScript + Vite 6，无 UI 框架、无外部字体/CDN |
| 后端 | Go 1.21+（标准库 `net/http`），`modernc.org/sqlite`（纯 Go，免 CGO），`golang.org/x/crypto/argon2` |
| 存储 | SQLite WAL，单连接串行事务；数据目录 `./data`（`yunote.db` + `session.key`） |
| 部署 | 多阶段 Dockerfile（node:22-alpine → golang:1.22-alpine → debian:bookworm-slim），非 root `1000:1000` |
| 测试 | Go `go test -race`（20 个 API/权限/安全用例）、Playwright（12 个浏览器 E2E 用例）、维护脚本套件（18 个备份/恢复/回滚/故障注入场景） |

## 目录结构

```
.
├── brand/                 品牌母版 YuNote.png 与需求原文
├── web/                   Vue 3 + TS + Vite 前端
│   ├── public/            favicon / apple-touch-icon / icon-192 / icon-512 / theme-init.js / manifest
│   └── src/
│       ├── components/    TopBar、LockScreen、ProtectionDialog、RecoveryDialog、ConflictDialog、Modal…
│       ├── composables/   useNote.ts（自动保存、冲突、权限状态机）
│       └── lib/           api、theme、clipboard、text、toast
├── server/                Go 后端（配置、存储、认证、限流、HTTP、备份校验工具）
│   ├── web/dist/          构建时嵌入的前端产物（由 scripts/build.sh 生成）
│   └── api_test.go        API / 权限 / 安全测试
├── scripts/               lib.sh（公共库）/ init / build / backup / verify-backup / restore / rollback / gen-icons
├── deploy/                nginx-yunote.conf（宝塔反向代理示例）
├── tests/e2e/             Playwright 配置与用例
├── tests/maintenance/     备份/恢复/回滚维护脚本测试套件（run.sh + note_client.py）
├── docs/screenshots/      验收截图
├── .github/workflows/     ci.yml、release.yml
├── Dockerfile / docker-compose.yml / .env.example
├── README.md / DEPLOY.md / TEST-REPORT.md / CHANGELOG.md
```

## 本地开发

需要 Node.js 22、Go 1.21+。

```bash
# 终端 1：启动后端（默认 127.0.0.1:8098，数据写入 ./data）
cd server && go run . -addr 127.0.0.1:8098
# 或用环境变量：YN_ADDR=127.0.0.1:8098 YN_DATA_DIR=./data YN_COOKIE_SECURE=false go run .

# 终端 2：启动前端开发服务器（/api 代理到 8098）
cd web && npm ci && npm run dev     # http://127.0.0.1:5173
```

开发模式下直接打开 `http://127.0.0.1:5173/`，前端会调用 `POST /api/new` 取得短码与创建凭据（与生产环境 `GET /` 的 302 流程等价）。

本地构建单二进制：

```bash
./scripts/build.sh        # 构建 web/dist → 复制到 server/web/dist → 编译 bin/yunote
./bin/yunote -version
```

## 配置项（环境变量）

所有配置集中在环境变量，默认值如下（`.env.example` 可直接复制为 `.env`）：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `YN_ADDR` | `0.0.0.0:8098` | 监听地址。容器内固定 `0.0.0.0:8098`，宿主机仅映射 `127.0.0.1:8098` |
| `YN_DATA_DIR` | `./data` | 容器内数据目录，存放 `yunote.db`、`session.key`、`backups` |
| `YN_HOST_DATA` | `./data` | 宿主机数据目录（compose 挂载来源），必须属于 `1000:1000` 且权限 `700` |
| `YN_DB_PATH` | `<data>/yunote.db` | SQLite 文件路径 |
| `YN_SECRET_KEY_FILE` | `<data>/session.key` | 创建凭据 HMAC 密钥；首次运行生成 32 字节随机值，**不覆盖已有值** |
| `YN_ALLOW_CREATE` | `true` | 关闭后 `/` 与 `POST /api/notes` 拒绝新建，已分享链接的原权限不受影响 |
| `YN_MAX_BODY_BYTES` | `1048576` | 正文 UTF-8 字节上限（1 MiB），前后端都校验，超限返回 413 且不截断 |
| `YN_SESSION_TTL_HOURS` | `12` | 解锁会话有效期；到期后重新锁定 |
| `YN_OWNER_TTL_DAYS` | `180` | 创建者管理凭据有效期 |
| `YN_TICKET_TTL_MINUTES` | `30` | 新建创建凭据有效期（刷新页面仍可用，sessionStorage 保存） |
| `YN_NOTE_TTL_DAYS` | `0` | 便签有效期，`0` 表示长期保存；仅影响新建便签，不删除已有便签 |
| `YN_PUBLIC_ORIGIN` | 空 | 对外访问地址（如 `https://n.wiu.us`），用于同源校验与 Secure Cookie 判断 |
| `YN_COOKIE_SECURE` | `auto` | `auto` 按请求是否 HTTPS 决定；也可强制 `true` / `false` |
| `YN_TRUSTED_PROXIES` | 空 | 逗号分隔 CIDR。仅这些地址发来的 `X-Forwarded-For/Proto` 被采信（Docker 部署示例：`127.0.0.1/32,172.16.0.0/12`） |
| `YN_RATE_CREATE_PER_MIN` | `30` | 每 IP 每分钟新建次数（`GET /` 与 `POST /api/notes` 共用预算） |
| `YN_RATE_WRITE_PER_MIN` | `600` | 每 IP 每分钟写请求数；自动保存约 12 次/分钟，留有充足余量 |
| `YN_RATE_UNLOCK_PER_15MIN` | `12` | 每 IP + 每便签 15 分钟解锁尝试次数 |
| `YN_RATE_UNLOCK_IP_PER_15MIN` | `60` | 每 IP 15 分钟解锁尝试总次数 |
| `YN_RATE_RECOVER_PER_15MIN` | `8` | 每 IP + 每便签 15 分钟恢复码尝试次数 |
| `YN_STATIC_DIR` | 空 | 仅开发用：从磁盘目录提供前端静态文件（生产使用内嵌资源） |

Argon2id 参数固定在 `server/config.go`：`t=2, m=64 MiB, p=2, keyLen=32`，每个密码使用 16 字节独立随机盐，哈希串自带 `v=19` 与参数（`argon2id$v=19$m=65536,t=2,p=2$salt$hash`），后续调参不影响旧哈希校验。

## 权限模型

| 模式 | 持链接未解锁者 | 密码验证成功后 |
| --- | --- | --- |
| 无密码 `none` | 可查看、编辑、复制、下载 | 无需密码 |
| 仅编辑加锁 `edit` | 可查看、复制、下载，**不能写入** | 可编辑（12 小时内有效） |
| 查看和编辑加锁 `view` | 只显示解锁界面，页面/接口均不返回正文、字数、版本或更新时间 | 可查看和编辑 |

- 创建者（`owner`）身份只授予**管理权**（设密、改密、取消保护、删除、恢复），不等于内容访问权：查看加锁时创建者同样需要密码解锁；恢复码只恢复管理身份，不绕过查看密码。
- 修改保护、修改密码、取消保护、删除都会撤销该便签的全部解锁会话（当前浏览器在刚验证过密码时保持解锁）。
- 删除需创建者 + 二次确认；已设密码时还必须验证当前密码。删除后 `body` 清空、会话全部撤销、旧链接返回 404。
- 首次设密生成一次性恢复码（`XXXX-XXXX-XXXX-XXXX-XXXX`，100 bit 熵）。恢复成功后轮换恢复码与创建者凭据，旧设备的创建者身份失效。
- 密码是访问控制，正文默认由服务器存储，**不宣称端到端加密**；已被他人复制的内容无法收回。

## 数据与接口

表结构（`server/store.go`，schema version 1）：

- `notes(id, slug UNIQUE, body, revision, lock_mode, pw_hash, owner_hash, recovery_hash, created_at, updated_at, expires_at, deleted_at)`
- `sessions(token_hash PK, note_id, role[owner|unlock], created_at, expires_at)`
- `meta(key, value)`

所有响应带 `Cache-Control: no-store`、`X-Robots-Tag: noindex, nofollow, noarchive`、`Referrer-Policy: no-referrer`、CSP、`X-Frame-Options: DENY`；写接口校验 `Origin/Referer` 同源与 `X-YN-CSRF` 双提交令牌。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/` | 开放新建时 302 到 `/{slug}#new=<ticket>`；关闭新建时返回页面提示 |
| GET | `/api/health` | 仅返回 `{status, version}` |
| GET | `/api/config` | 前端配置（版本、是否允许新建、正文上限、密码长度、会话时长） |
| POST | `/api/new` | 分配短码与创建凭据（开发模式与前端引导使用） |
| POST | `/api/notes` | 携带 `slug + ticket + body + lockMode + password` 原子创建，返回创建者会话 |
| GET | `/api/notes/{slug}` | 读取便签；查看加锁且未解锁时仅返回 `{locked:true, isOwner, canEdit}` |
| PUT | `/api/notes/{slug}` | 保存 `{body, revision}`；版本不匹配返回 409（含云端正文） |
| DELETE | `/api/notes/{slug}` | 创建者删除，已设密码需 `{password}` |
| POST | `/api/notes/{slug}/unlock` | 验证密码，建立 12 小时解锁会话 |
| POST | `/api/notes/{slug}/lock` | 手动重新锁定当前浏览器 |
| PUT | `/api/notes/{slug}/protection` | 创建者设置/修改/取消保护（已设密码需 `currentPassword`） |
| POST | `/api/notes/{slug}/recover` | 用恢复码恢复管理身份并轮换恢复码 |

## 安全与隐私

- **凭据存储**：密码用 Argon2id 加盐哈希；创建者凭据、恢复码、会话令牌只存 SHA-256 摘要；`session.key` 仅用于签名创建凭据。
- **Cookie**：`yn_owner`（创建者凭据，HttpOnly，180 天）、`yn_sid`（解锁会话，HttpOnly，12 小时）、`yn_cid`（浏览器标识，HttpOnly，1 年）、`yn_csrf`（双提交令牌，非 HttpOnly，12 小时）。生产 HTTPS 下自动加 `Secure`，全部 `SameSite=Lax`、`Path=/`。
- **XSS/注入**：前端全部使用文本绑定，`textarea` 纯文本渲染；后端 JSON 输出 `SetEscapeHTML(false)` 且从不拼接 HTML；CSP 禁止内联脚本（主题引导脚本为同源外部文件 `/theme-init.js`）。
- **缓存与索引**：页面与 API 全部 `no-store`，静态资源内容哈希后长期缓存；`robots.txt` 全站禁止抓取，响应头 `X-Robots-Tag`。
- **日志**：访问日志只记录方法、脱敏路径（便签路径统一记为 `/:note`）、状态码、字节数、耗时与来源 IP；不记录正文、密码、Cookie、查询串。
- **限流**：内存固定窗口限流，按来源 IP 与便签维度分别限制新建、写入、解锁、恢复码尝试，超限返回 429 与 `Retry-After`。
- **CSRF**：所有写请求必须同源且携带与 Cookie 一致的 `X-YN-CSRF`；创建请求还额外要求绑定当前浏览器 `yn_cid` 的 HMAC 创建凭据。
- **首屏零内容**：`/{slug}` 只返回 SPA 壳，正文只通过鉴权后的 API 获取。

## 测试

```bash
# 后端：vet + race 单测 + 接口/权限测试（20 个用例）
cd server && go vet ./... && go test -race -count=1 ./...

# 前端类型检查与构建
cd web && npm run typecheck && npm run build

# 浏览器 E2E（需先启动服务在 127.0.0.1:8098）
cd tests/e2e && npm ci && npx playwright install chromium && npx playwright test

# 维护脚本套件：在隔离目录用 Docker 验证备份/校验/恢复/回滚与故障注入（18 个场景）
# 需已构建镜像，例如 docker build -t yunote:test .，然后：
YN_IMAGE=yunote:test bash tests/maintenance/run.sh
```

维护脚本套件使用临时目录与独立端口，不触碰仓库的 `data/`、`backups/`，覆盖全新安装权限校验、缺少密钥拒绝备份、密钥/数据库损坏、SHA256 不匹配、恢复中断与 SIGTERM、启动失败与样本校验失败自动回滚、并发拒绝、正常恢复后原管理凭据仍有效等场景。

完整验收记录、实际命令与结果、未验证项见 [TEST-REPORT.md](TEST-REPORT.md)。

## 数据安全与备份恢复

- **数据目录权限**：容器以 `1000:1000` 运行，`data/`、`backups/` 属主必须为 `1000:1000`、权限 `700`，`session.key` 权限 `600`；`scripts/init.sh` 会修正并逐项校验，不满足即报错退出。
- **备份格式 v2**：每个归档包含 `yunote.db`（`VACUUM INTO` 在线快照）、`session.key`、`manifest.txt`、`report.json` 四个非空文件；缺少 `session.key` 时拒绝备份，不再降级打包。先写临时归档、完整校验通过后原子重命名。
- **校验**：解压前拒绝绝对路径、目录穿越、重复条目、链接与特殊文件；逐项核对清单字段、三个 SHA256、密钥格式、SQLite 完整性、schema 版本、便签数量与样本便签摘要。
- **恢复与回滚**：互斥锁 + 持久化阶段记录；恢复前完整备份当前数据目录（含 WAL/SHM）并验证可恢复；停服确认后替换数据与匹配密钥，清理不匹配的 WAL/SHM；启动后校验健康接口、数据库与样本便签。任何失败或 `SIGINT/SIGTERM/SIGHUP` 中断都会再次停服并自动回滚，保留安全备份与失败记录，命令返回非零；回滚失败时保留恢复材料并给出人工步骤。
- **并发与断电**：`flock` 拒绝并发维护；阶段记录写入 `backups/.maintenance/active`，下次执行可识别未完成操作并安全继续或先回滚；清理临时目录不会删除安全备份。

## 部署

Docker 镜像部署与本地构建两种路径、宝塔 Nginx 反代、HTTPS、备份/恢复/回滚脚本见 [DEPLOY.md](DEPLOY.md)。

## 文档索引

- [DEPLOY.md](DEPLOY.md)：部署、反代、Cloudflare、权限要求、备份校验、恢复与中断处理
- [TEST-REPORT.md](TEST-REPORT.md)：验收测试记录
- [CHANGELOG.md](CHANGELOG.md)：版本变更
- [brand/REQUIREMENTS.md](brand/REQUIREMENTS.md)：1.0.0-alpha.2 原始需求
