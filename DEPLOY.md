# YuNote 部署指南（Debian + 宝塔 Nginx + Docker）

目标环境：Debian 12、Docker Engine 24+（含 `docker compose` v2）、宝塔面板 Nginx，正式域名 `https://note.wiu.us`，建议部署目录 `/opt/yunote`。

> 本文所有命令均假设在 `/opt/yunote` 下执行。部署脚本只操作本目录的 `./data` 与 `./backups`，**不会**删除旧站文件、覆盖已有数据库或触碰其它站点。首次安装使用空数据库；旧站（note.wiu.us 旧服务）的便签、密码与链接不导入，旧链接在本站返回「便签不存在」，不会自动创建同名空便签。

## 1. 目录与文件

把仓库（或发布 ZIP）放到 `/opt/yunote`，至少包含：

```
Dockerfile  docker-compose.yml  .env.example  VERSION
scripts/    deploy/nginx-yunote.conf
server/     web/
```

## 2. 配置

```bash
cd /opt/yunote
cp .env.example .env
vi .env
```

必须检查的项：

| 变量 | 建议值 | 说明 |
| --- | --- | --- |
| `YN_PUBLIC_ORIGIN` | `https://note.wiu.us` | 同源校验与 Secure Cookie 判断；不要带结尾斜杠 |
| `YN_PORT` | `8098` | 宿主机仅监听 `127.0.0.1:8098`，由 Nginx 反代 |
| `YN_IMAGE` | `ghcr.io/gty93/yunote:1.0.0-alpha.1` | 镜像部署时使用；本地构建可保持默认 |
| `YN_ALLOW_CREATE` | `true` | 设为 `false` 可关闭匿名新建，已分享链接仍按原权限工作 |
| `YN_TRUSTED_PROXIES` | `127.0.0.1/32,172.16.0.0/12` | 只信任这些地址的 `X-Forwarded-*`。Docker 端口映射下容器看到的来源是网桥网关（172.x），故包含 `172.16.0.0/12`；如改为 host 网络或其它网段请按实际调整 |

其它配置见 [README.md](README.md#配置项环境变量)。

## 3. 部署路径 A：镜像部署（推荐）

```bash
cd /opt/yunote
./scripts/init.sh
```

脚本会：生成 `.env`（若不存在）→ 创建 `data/`、`backups/` → 在缺失时生成 `data/session.key`（已有值不覆盖，并校验 64 位十六进制格式）→ 把 `data/`、`backups/` 修正为 `1000:1000`、权限 `700`，`session.key` 权限 `600` → **逐项验证**所有权与权限，任何一项不满足立即报错退出，不会启动容器 → `docker compose pull && docker compose up -d` → 等待 `/api/health` 通过。

容器内进程以 `1000:1000` 运行，因此宿主机数据目录必须属于 `1000:1000`。`init.sh` 需要 root 权限执行 `chown`；若以普通用户运行且目录属主不是 `1000:1000`，脚本会明确报错并退出（提示执行 `chown -R 1000:1000 data`），不会静默忽略。`--local` 表示不拉取镜像、直接使用本地已有镜像（CI 与离线环境使用）。

若 GHCR 包为私有，先登录：`echo <PAT> | docker login ghcr.io -u <用户名> --password-stdin`。

## 4. 部署路径 B：本地构建

```bash
cd /opt/yunote
./scripts/init.sh --build      # docker compose up -d --build
```

或手动：

```bash
docker build -t yunote:1.0.0-alpha.1 --build-arg VERSION=1.0.0-alpha.1 .
# 在 .env 中设置 YN_IMAGE=yunote:1.0.0-alpha.1，然后：
docker compose up -d --no-build
```

本地构建不需要 Node/Go 环境，全部在 Docker 多阶段构建内完成（node:22-alpine → golang:1.22-alpine → debian:bookworm-slim）。最终镜像内是单个静态二进制 `/app/yunote`，以 `1000:1000` 非 root 用户运行，根文件系统只读，仅 `/app/data` 可写、`/tmp` 为 16 MiB tmpfs。

验证：

```bash
docker compose ps                                   # STATUS 应为 Up (healthy)
curl -fsS http://127.0.0.1:8098/api/health          # {"status":"ok","version":"1.0.0-alpha.1"}
docker exec yunote id                               # uid=1000(yunote) gid=1000(yunote)
docker exec yunote ls -la /app/data                 # yunote.db  yunote.db-wal  session.key
docker compose logs --tail=20 yunote
```

## 5. 宝塔 Nginx 反向代理

1. 在宝塔「网站」中新建站点 `note.wiu.us`（纯静态即可），申请/部署 SSL 证书（Let's Encrypt 或已有证书）。
2. 将 `deploy/nginx-yunote.conf` 的 `map`、`log_format` 放到 `http {}` 内（可放在该站点配置文件顶部，或加入 `/www/server/nginx/conf/nginx.conf` 的 `http {}` 后 `include` 站点配置）。
3. 将 `server {}` 段的证书路径改为宝塔实际路径（`/www/server/panel/vhost/cert/note.wiu.us/fullchain.pem` 与 `privkey.pem`）。
4. 保存并重载：`nginx -t && nginx -s reload`（或在宝塔面板重载）。
5. 验证：

```bash
curl -I https://note.wiu.us/                       # 302 到 /<12位短码>#new=...
curl -s https://note.wiu.us/api/health             # {"status":"ok","version":"1.0.0-alpha.1"}
curl -sI https://note.wiu.us/ | grep -i -E "cache-control|referrer-policy|x-robots-tag"
```

要点说明：

- **访问日志脱敏**：配置中的 `map $uri $yunote_log_uri` 会把 `/{slug}` 记为 `/:note`、`/api/notes/...` 记为 `/api/notes/:note`，避免短码落盘；应用自身日志同样脱敏，不记录正文、密码、凭据与查询串。宝塔默认站点日志格式仍会记录完整 URI，请确认该站点 `access_log` 使用了 `yunote_safe` 格式。
- **Cloudflare 缓存绕过**：页面与 API 已返回 `Cache-Control: no-store`，Nginx 也关闭了 `proxy_cache`。若域名开启 Cloudflare 橙云代理，请额外在 Cloudflare 添加 Cache Rule：`note.wiu.us/*` → **Bypass cache**，防止任何边缘缓存返回他人的便签内容。
- **可信代理**：应用只采信来自 `YN_TRUSTED_PROXIES` 的 `X-Forwarded-For / X-Forwarded-Proto`，不信任任意来源的转发头。若使用 Cloudflare 代理，按 `deploy/nginx-yunote.conf` 末尾注释配置 `set_real_ip_from` 与 `real_ip_header CF-Connecting-IP`，使 Nginx 的 `$remote_addr` 为真实客户端 IP，限流才准确。若不用 Cloudflare，建议仅保留 DNS 解析（灰云）。
- **复制链接**：前端用 `location.origin + '/' + slug` 生成链接，经 HTTPS 反代访问时即为 `https://note.wiu.us/<slug>`，不包含密码、会话或创建凭据。

## 6. 数据卷与密钥

- `./data:/app/data`：`yunote.db`（SQLite WAL）、`session.key`（创建凭据签名密钥）、`backups/`（如需容器内快照）。宿主机目录可用 `YN_HOST_DATA` 指定（默认 `./data`，CI 使用 `./.ci-data`）。
- 权限要求：`data/` 与 `backups/` 属主 `1000:1000`、权限 `700`；`session.key` 权限 `600`；不得使用 `chmod 777`，应用容器不得以 root 运行（镜像内 `USER 1000:1000`）。
- 首次启动自动生成 `session.key`（32 字节随机，权限 600），已有文件绝不覆盖；`init.sh` 也会提前生成并 `chown 1000:1000`，同时验证格式与权限。
- 容器删除重建（`docker compose down && docker compose up -d`）后数据、会话密钥、创建者身份与解锁状态保持不变（已由自动化演练验证，见 TEST-REPORT）。
- **`data/`、`backups/`、`.env` 已在 `.gitignore` 与 `.dockerignore` 中排除**，不会进入 Git 或镜像构建上下文。

## 7. 备份、校验、恢复与回滚

备份包含便签正文与 `session.key`，属于敏感数据：`backups/` 目录权限 700、归档权限 600，请限制服务器访问并妥善保管。

### 7.1 在线备份（服务不中断）

```bash
cd /opt/yunote
./scripts/backup.sh
# 备份完成：/opt/yunote/backups/yunote-20261217-090320.tar.gz
#   版本：1.0.0-alpha.1  格式：v2  便签数：12  创建时间：2026-12-17T01:03:20Z
#   db_sha256：5e99...
```

每个归档必须包含四个非空且可读的文件：

| 文件 | 内容 |
| --- | --- |
| `yunote.db` | 容器内 `VACUUM INTO` 生成的一致性快照（不复制正在写入的主库） |
| `session.key` | 与该实例匹配的会话密钥（缺失即拒绝备份，不再降级打包） |
| `manifest.txt` | 备份清单，含 `version`、`backup_format_version`、`created_at`、`schema_version`、`notes`、`db_sha256`、`session_key_sha256`、`report_sha256`，以及样本便签的 `sample_note_id`、`sample_note_sha256` |
| `report.json` | `-backup` 生成的数据库校验报告（完整性、表结构、schema 版本、便签数、样本便签摘要） |

实现细节：

- 先写入 `backups/.incomplete-<时间>-<pid>.tar.gz` 临时归档，调用完整校验流程通过后，再在同一文件系统内 `mv` 原子重命名为最终文件；失败时清理不完整产物，已有备份不受影响。
- 临时目录用 `umask 077` + `mktemp -d` 创建（权限 700）；`backups/` 权限 700，归档权限 600。
- 备份过程持有维护互斥锁；存在未完成的恢复操作时拒绝备份。
- 输出与日志不包含密钥正文与便签正文，只记录路径、版本、数量与哈希。
- 可将备份目录指向其它磁盘：`YN_BACKUP_DIR=/mnt/backup/yunote ./scripts/backup.sh`。

### 7.2 校验备份

```bash
./scripts/verify-backup.sh backups/yunote-20261217-090320.tar.gz
# 校验通过：version=1.0.0-alpha.1 created_at=... schema=1 notes=12 db_sha256=...
```

校验项：

1. **安全解压**：解压前检查归档条目，只允许 `yunote.db`、`session.key`、`manifest.txt`、`report.json` 四个普通文件；拒绝绝对路径、目录穿越、重复条目、目录、链接与特殊文件；缺失任一必需文件即失败（缺少 `session.key` 的旧备份会明确提示禁止常规恢复）。
2. **清单字段**：8 个必需字段必须各出现一次且非空；`backup_format_version` 必须为 `2`。
3. **SHA256**：数据库、密钥、报告三者与清单逐一比对，任一不匹配立即失败。
4. **密钥格式**：`session.key` 必须为 64 位十六进制。
5. **报告一致性**：`report.json` 的 `ok=true`、`integrity=ok`，便签数、schema 版本、样本便签摘要与清单一致。
6. **数据库**：用 `-verify-backup` 只读打开快照，`PRAGMA integrity_check = ok`，存在 `notes/sessions/meta` 表，`schema_version` 匹配，统计未删除便签数，并重算样本便签摘要（对最新便签的 ID 与正文做 SHA-256）与清单/报告比对。空库允许 `notes=0`。

### 7.3 恢复（预检、安全备份、失败自动回滚）

```bash
./scripts/restore.sh backups/yunote-20261217-090320.tar.gz
```

阶段（每一步写入 `backups/.maintenance/active` 持久化记录，并追加到 `backups/maintenance.log`）：

1. **加锁**：对 `backups/.maintenance/lock` 取非阻塞互斥锁，已有维护操作时立即报错退出；同时识别上次未完成的操作（见 7.5）。
2. **预检**：完整校验归档、检查临时目录/数据分区/备份分区可用空间。预检失败不会停止服务、不会修改数据，同时清除阶段记录并写入失败记录，避免下次维护被误判为未完成操作。
3. **停服**：`docker compose stop -t 30 yunote`，轮询确认容器完全退出；停服失败则中止，禁止替换文件。
4. **安全备份**：把当前数据目录完整打包（含 `session.key` 与存在的 `yunote.db-wal` / `yunote.db-shm`）到 `backups/pre-restore-<时间>.tar.gz`（权限 600），再安全解压到临时目录并验证密钥格式与数据库完整性；验证失败则清理该备份、重启原服务并退出。
5. **替换**：删除不匹配的 `-wal/-shm` 与遗留快照，原子替换 `yunote.db` 与 `session.key`，恢复属主 `1000:1000` 与权限（目录 700、文件 600）。
6. **启动与校验**：启动容器并等待 `/api/health`；在容器内运行 `-verify-backup /app/data/yunote.db`，核对便签数量、schema 版本、样本便签 ID 与摘要和清单完全一致。全部通过才报告成功。

失败处理：

- 数据替换后的任何失败（启动失败、健康检查超时、数据库或样本校验失败）以及 `Ctrl-C` / `SIGTERM` / `SIGHUP` 中断，都会**再次停服并确认停止**，从安全备份恢复原数据、原密钥与原 WAL，恢复权限后启动并校验。
- 失败记录写入 `backups/failed-restore-<时间>.log`（失败阶段、原因、安全备份路径、回滚结果），**即使回滚成功，`restore.sh` 仍返回非零状态**；预检阶段失败同样写入记录（`rollback=not-needed` 或 `service-restarted`），但不会产生安全备份。
- 回滚失败时保留安全备份，并把恢复材料复制到 `backups/recovery-<时间>/`，输出逐步人工恢复命令，退出码为 2。

### 7.4 回滚到旧备份 / 旧镜像

```bash
./scripts/rollback.sh backups/yunote-20261217-090320.tar.gz                 # 仅回滚数据
./scripts/rollback.sh backups/yunote-20261217-090320.tar.gz ghcr.io/gty93/yunote:1.0.0-alpha.1  # 同时切回旧镜像
```

`rollback.sh` 复用 `restore.sh` 的全部锁、预检、安全备份与自动回滚逻辑；指定镜像时通过 `YN_IMAGE` 让 compose 在恢复成功后用旧镜像重建容器。

### 7.5 中断、断电与并发

- **执行锁**：`backup.sh`、`restore.sh`、`rollback.sh` 取互斥锁，`verify-backup.sh` 取共享锁；并发执行恢复会被拒绝。
- **持久化阶段**：恢复的每个阶段写入 `backups/.maintenance/active`（`op`、`phase`、`archive`、`safety`、`pid`）。若进程被 `kill -9`、断电或强制中断，下次执行 `restore.sh` 会读取该文件：
  - 处于 `precheck/stop/backup`：数据未被替换，确认服务运行后继续本次恢复；
  - 处于 `replace/start/verify/rollback/rollback_failed`：先停服确认，从记录的安全备份自动回滚到操作前数据并验证，然后继续本次恢复；
  - 找不到安全备份或阶段无法识别：拒绝继续并提示人工处理，不删除任何备份。
- **不删除唯一备份**：临时目录清理只删除本次运行的 `mktemp` 目录；安全备份、失败记录、回滚材料永久保留，直到人工清理。

建议每次升级前执行一次 `./scripts/backup.sh`，保留最近若干份归档并定期演练恢复。

## 8. 升级流程

```bash
cd /opt/yunote
./scripts/backup.sh                         # 1. 升级前备份
vi .env                                     # 2. 修改 YN_IMAGE 为新版本（不覆盖旧标签）
docker compose pull                         # 3. 拉取新镜像
docker compose up -d                        # 4. 重建容器（数据卷保留）
docker compose ps                           # 5. 等待 healthy
curl -fsS http://127.0.0.1:8098/api/health
```

升级只替换程序与镜像，`./data` 中的数据库与密钥保持不变；应用启动时只做 `CREATE TABLE IF NOT EXISTS` 与 `schema_version` 校验，不会清空数据。新版本若变更 schema 需在发布说明中提供迁移，本版本无迁移。

## 9. 关闭匿名新建

```bash
# .env
YN_ALLOW_CREATE=false
docker compose up -d
```

`/` 会显示「本站暂未开放新建便签」；`POST /api/notes` 返回 403 `create_disabled`；已存在的便签仍按原权限读取、编辑、解锁与删除。

## 10. 故障排查

| 现象 | 排查 |
| --- | --- |
| 容器启动即退出 | `docker compose logs yunote`；确认 `./data` 属主为 `1000:1000`、权限 700：`chown -R 1000:1000 data && chmod 700 data`；`init.sh` 也会逐项校验并给出具体原因 |
| 恢复命令提示「另一个维护操作正在进行中」 | 已有备份/恢复/回滚进程持有锁；等待其结束（`ps aux | grep yunote` 或查看 `backups/maintenance.log`），不要手工删除 `.maintenance/lock` |
| 恢复失败并已自动回滚 | 查看 `backups/failed-restore-<时间>.log` 与 `backups/maintenance.log` 确认失败阶段；原数据与安全备份均已保留 |
| 502 Bad Gateway | 确认 `docker compose ps` 为 healthy、`curl http://127.0.0.1:8098/api/health` 正常、Nginx `proxy_pass` 端口与 `YN_PORT` 一致 |
| 一直提示「密码不正确」但密码没错 | 确认 `YN_PUBLIC_ORIGIN` 与访问域名一致；HTTP 访问时 `YN_COOKIE_SECURE` 不应为 `true` |
| 复制链接不是 https | 确认经 Nginx HTTPS 访问，且 `YN_PUBLIC_ORIGIN=https://note.wiu.us` |
| 提示操作过于频繁 | 429 表示触发限流；检查 `YN_TRUSTED_PROXIES` 是否让限流按真实 IP 计算，必要时调高对应 `YN_RATE_*` |
| 修改后一直「保存失败·重试」 | 查看 `docker compose logs`；确认磁盘未满、容器用户对 `data/` 有写权限、正文未超过 `YN_MAX_BODY_BYTES` |
| 升级后创建者身份失效 | 是否误删 `data/session.key`；使用恢复码恢复管理身份（恢复码不绕过查看密码） |

## 11. 发布镜像（维护者）

- 推送到 `main` 或提 PR 会触发 `.github/workflows/ci.yml`（前端类型检查/构建、`go vet`、`go test -race`、Playwright E2E、Docker 构建与非 root/持久化检查，以及在隔离目录中运行 `tests/maintenance/run.sh` 完整覆盖备份、校验、恢复、回滚、故障注入、并发与中断场景）。CI 中 Docker 测试使用专用数据目录 `.ci-data`（`sudo chown -R 1000:1000 .ci-data && sudo chmod 700 .ci-data`），并以 `sudo -E ./scripts/init.sh --local` 启动。
- `.github/workflows/release.yml` 仅支持手动触发，需输入与 `VERSION` 一致的版本号和确认口令 `PUBLISH`；前置任务校验：当前提交是 `origin/main` 最新提交、该提交有成功的 main 分支 push CI 运行（全部检查通过）、同名 Git 标签与镜像标签均不存在；发布任务只推送 `ghcr.io/gty93/yunote:<version>`，**不推送 `latest`、不覆盖旧版本**。发布权限仅授予 `publish` 任务（`packages: write`、`contents: write`，并绑定 `release` Environment 供人工审批）。
