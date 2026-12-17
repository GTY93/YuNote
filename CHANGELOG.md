# 1.0.0-alpha.2

支持 /kk 等 2–32 位自定义便签地址，保留随机首页、签名凭据和首次保存冲突保护。默认域名 n.wiu.us。

# 更新日志

本项目遵循语义化版本；版本号在 `VERSION`、`server/config.go`、`web/package.json`、`tests/e2e/package.json`、`Dockerfile` 默认参数与镜像标签中保持一致。

## 1.0.0-alpha.1 — 2026-12-17

首个公开测试版本，完成「一个链接一张便签」的完整可用流程。

### 新增

- **编辑器**：打开即写，原生纯文本 `textarea`，960px 居中版心、17px/1.75 行高，保留空格、换行、缩进，超长链接自动折行，底部显示字符数。
- **自动保存**：输入停顿 700ms 提交、持续输入约 5 秒强制提交、`Ctrl/Cmd+S` 立即保存、输入法合成期间不保存半成品；单页串行保存并合并待保存修改；顶栏六种保存状态；`beforeunload` 未保存提醒。
- **离线与冲突**：断网保留内存文本并提示「离线·未同步」，恢复网络自动补存；写入携带 `revision`，409 冲突对话框支持「保留我的副本 / 加载云端版本 / 确认以本地覆盖」。
- **链接与创建**：`/` 生成 12 位密码学随机短码并 302 到 `/{slug}`；短期 HMAC 创建凭据绑定短码与浏览器 `cid` Cookie；空白访问不写库；首次保存非空正文或保护设置时原子创建；未知/删除/过期链接显示明确状态与新建入口。
- **权限**：无密码 / 仅编辑加锁 / 查看和编辑加锁三种模式；查看加锁未授权时页面与 API 均不返回正文、版本、字数；Argon2id（64 MiB、t=2、p=2）加独立随机盐与参数版本；12 小时解锁会话按便签隔离；改密/改保护撤销旧解锁；手动重新锁定。
- **创建者与恢复码**：独立随机创建者凭据（库内仅存摘要，HttpOnly Cookie 关联会话）；首次设密展示一次性恢复码，可在另一设备恢复管理身份并轮换恢复码与创建者凭据；恢复码不绕过查看密码；删除需创建者 + 二次确认（已设密码需验证当前密码）。
- **隐私与防护**：全站 `no-store`、`noindex`、`no-referrer`、CSP、`X-Frame-Options: DENY`；写接口同源 + 双提交 CSRF 校验；访问日志路径脱敏；按来源 IP/便签限流（新建、写入、解锁、恢复码）；正文 1 MiB UTF-8 字节校验，超限 413 不截断。
- **界面**：YuNote 专属图标（透明标志、favicon、180px Apple Touch Icon、192/512px PNG）本地打包；浅色/深色/跟随系统三态主题，首屏无闪烁；移动端底部面板、动态视口、安全区、44px 触控区域；320/390/1440px 响应式。
- **部署**：多阶段 Dockerfile（前端构建 → Go 编译嵌入 → debian-slim），非 root `1000:1000`，只读根文件系统，健康检查 `/api/health`；`docker-compose.yml`、`.env.example`、`scripts/init.sh`、宝塔 Nginx 反代示例（含日志脱敏、Cloudflare 说明）。
- **运维**：`yunote -backup`（`VACUUM INTO` 在线快照并输出含样本便签摘要的校验报告）、`-verify-backup`（完整性/表结构/schema/数量/样本摘要校验，兼容 WAL）、`scripts/backup.sh`、`verify-backup.sh`、`restore.sh`、`rollback.sh`。
- **测试与流水线**：Go `go test -race` 20 个接口/权限/安全用例；Playwright 12 个 E2E 用例与 8 张验收截图；`tests/maintenance/run.sh` 18 个维护脚本场景；GitHub Actions `ci.yml`（类型检查、构建、vet、race 单测、E2E、Docker 构建与非 root/持久化、完整维护脚本套件）与手动触发的 `release.yml`（校验 main 最新提交 CI 通过、禁止覆盖旧版本、不推 `latest`）。

### 修复（首次发布前 P0 加固）

- **CI 与数据目录权限**：`.github/workflows/ci.yml` 在 Docker 测试前创建专用目录 `.ci-data` 并 `chown 1000:1000`、`chmod 700`，容器内校验 UID/GID、`session.key` 权限 600 与数据库创建，再写入便签、删除重建容器验证正文、密钥与原管理凭据保持有效。`scripts/init.sh` 新增 `YN_HOST_DATA` 支持，修正并逐项校验属主与权限（失败即报错退出，不静默忽略），`--local` 用于离线/CI 环境。
- **备份完整性（格式 v2）**：归档必须包含 `yunote.db`、`session.key`、`manifest.txt`、`report.json` 四个非空文件；清单新增 `backup_format_version`、`session_key_sha256`、`report_sha256`、`sample_note_id`、`sample_note_sha256`；缺少 `session.key` 时拒绝备份（移除降级打包）；`-backup` 报告新增样本便签 ID 与正文摘要；`-verify-backup` 兼容 WAL 快照并重算样本摘要。备份先写临时归档、完整校验后原子重命名，失败清理不完整产物。
- **安全解压与校验**：解压前检查归档条目，拒绝绝对路径、目录穿越、重复条目、目录、链接与特殊文件；缺失密钥的旧备份禁止常规恢复并说明原因；逐项校验清单、三个 SHA256、密钥格式、报告一致性、SQLite 完整性、schema 版本、便签数与样本摘要；日志不输出密钥与正文。
- **恢复与自动回滚**：`restore.sh` 重写为「互斥锁 → 预检（校验归档与磁盘空间）→ 停服并确认 → 安全备份当前数据（含 WAL/SHM）并验证可恢复 → 替换数据与匹配密钥、清理不匹配 WAL/SHM、恢复权限 → 启动并校验健康/数据库/样本」；任一阶段失败或 `SIGINT/SIGTERM/SIGHUP` 中断都会再次停服、自动回滚并验证，即使回滚成功也返回非零，失败记录写入 `backups/failed-restore-<时间>.log`，回滚失败保留材料并给出人工步骤。新增持久化阶段记录（`backups/.maintenance/active`）与维护日志，支持断电/强杀后的续做或先回滚。
- **测试**：新增 `tests/maintenance/run.sh`（18 个场景，覆盖全新安装、权限无法修正、容器重建、空库/正常备份、缺少密钥、密钥损坏、数据库损坏、SHA256 不匹配、中断恢复、启动失败回滚、样本校验失败回滚、SIGTERM 中断、自动回滚结果、并发拒绝、正常恢复）与 `tests/maintenance/note_client.py`；CI 实际调用 `backup.sh`/`verify-backup.sh`/`restore.sh` 与完整套件。

### 已知限制

- 单实例部署（SQLite + 内存限流），不支持多副本横向扩展。
- 不提供注册、便签列表、搜索、富文本、附件、AI、实时协作、后台管理面板。
- 密码是访问控制而非端到端加密；正文由服务器存储。
- 浏览器本地不持久化正文，强制关闭浏览器后未保存内容可能丢失（离开前会提示并支持下载副本）。
