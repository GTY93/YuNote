# 1.0.0-alpha.2

前端类型检查、生产构建通过。Go 1.23.8 单测 21 项通过。本地 Chromium 隔离测试通过 /kk 加载、首次自动保存、刷新、另一浏览器读取、首页随机打开。完整 E2E、race、Docker、GitHub Actions 与线上域名尚未复测。下文为历史版本报告。

# YuNote 1.0.0-alpha.1 验收测试报告

测试日期：2026-12-17  
测试环境：Linux 6.6.69（Ubuntu 22.04 容器沙箱）、Go 1.21.4 linux/amd64、Node.js v22.22.3、Playwright 1.64.1（Chromium headless）、Docker 27.5.1 / Docker Compose v2.33.0、Python 3.11  
被测版本：`1.0.0-alpha.1`（`VERSION`、Go `Version` 常量、`web/package.json`、`tests/e2e/package.json`、`Dockerfile` 默认参数、`docker-compose.yml` 镜像标签与 `ci.yml` 中的 `VERSION` 一致）

所有测试均在隔离环境执行：Docker 测试使用临时目录、端口 `18098/18099` 与测试容器名 `yunote`，未接触正式服务器、真实数据、生产 `.env` 或密钥；未推送 GitHub、未发布镜像。

## 1. 结果总览

| 项目 | 命令 | 结果 |
| --- | --- | --- |
| 前端类型检查 | `cd web && npm run typecheck` | 通过，0 错误 |
| 前端构建 | `cd web && npm run build` | 通过（`index.html` 1.20 kB、CSS 15.11 kB、JS 130.66 kB、logo 54.83 kB） |
| Go 静态检查 | `cd server && go vet ./...` | 通过 |
| Go race 单测/接口测试 | `cd server && go test -race -count=1 ./...` | **ok，20/20 通过**（2.863s） |
| 浏览器 E2E | `cd tests/e2e && npx playwright test` | **12 passed（31.6s）** |
| Docker 镜像构建 | `docker build -t yunote:test --build-arg VERSION=1.0.0-alpha.1 .` | 通过，镜像 85 MB |
| 维护脚本套件 | `YN_IMAGE=yunote:test bash tests/maintenance/run.sh` | **18/18 通过，0 条断言失败** |
| CI 步骤本地模拟 | `init.sh --local` + 容器重建 + `backup.sh`/`verify-backup.sh`/`restore.sh` | 通过（`CI_DRILL_OK`） |

## 2. 后端测试（`server/api_test.go`，20 个用例）

```text
$ cd server && go vet ./... && go test -race -count=1 ./...
ok  github.com/GTY93/YuNote/server  2.863s
```

```text
--- PASS: TestHealthAndConfig            健康检查仅返回 status/version，配置接口与隐私响应头
--- PASS: TestBlankVisitsDoNotCreateRecords  连续 5 次访问 / 不产生任何记录，短码为 12 位小写字母数字
--- PASS: TestCreateUpdateConflictAndPersist 创建、另一浏览器读取、revision 校验、过期版本 409 返回云端正文、清空保存
--- PASS: TestConcurrentWritersOneWins   两路并发 PUT 同一 revision：恰好一个 200、一个 409
--- PASS: TestTicketBoundToBrowserAndSlug 创建凭据绑定浏览器 cid 与短码，过期/跨浏览器/跨短码均 403；已有记录 409 slug_taken
--- PASS: TestEmptyCreateRejected        空正文且无保护时拒绝创建
--- PASS: TestUnknownSlugNeverAutoCreates 未知短码 GET/PUT 均 404，不自动建空记录
--- PASS: TestEditLockPermissions        仅编辑加锁：他人可读不可写、不能改密/删除；正确密码解锁可编辑；重新锁定；恢复码恢复并轮换；旧创建者失效；改密撤销旧解锁
--- PASS: TestViewLockHidesContentEverywhere 查看加锁：未授权响应与页面 HTML 均无正文/版本/字数；解锁后可编辑；取消保护需当前密码
--- PASS: TestUnlockSessionExpiry        解锁会话过期后立即回到锁定状态，写入 403
--- PASS: TestDeleteRequiresOwnerAndPassword 删除需创建者 + 当前密码；删除后正文清空、会话撤销、链接 404
--- PASS: TestCSRFAndOriginChecks        缺少/跨站 Origin、缺少/错误 CSRF 令牌均 403，正确令牌 200
--- PASS: TestBodySizeLimit              恰好 1 MiB 可保存；1 MiB+1 字节返回 413 且不截断、不落库；创建同样限制
--- PASS: TestRateLimits                 解锁按 IP+便签限流（429 + Retry-After）；新建按 IP 限流
--- PASS: TestAllowCreateDisabled        YN_ALLOW_CREATE=false：/ 返回页面、创建 403、已分享便签仍可读写
--- PASS: TestLogRedaction               访问日志路径脱敏规则（短码 → /:note，接口 → /api/notes/:note）
--- PASS: TestBackupAndVerify            VACUUM INTO 快照可校验、不覆盖已有文件、损坏文件校验失败、样本便签摘要正确
--- PASS: TestSecurityHeadersOnPages     页面与图标响应头、Content-Type
--- PASS: TestTrustedProxyIPResolution   仅可信代理的 X-Forwarded-For 被采信
--- PASS: TestSessionKeyPersists         session.key 首次生成后保持不变
```

## 3. 浏览器 E2E（Playwright，12 个用例）

```text
$ cd tests/e2e && npx playwright test
  ✓   1 新建、自动保存、刷新、跨浏览器读取、复制、下载与删除 (3.4s)
  ✓   2 连续访问空白页不会堆积空记录 (414ms)
  ✓   3 仅编辑加锁：他人可读不可写，解锁后可编辑，恢复码可恢复管理身份 (6.6s)
  ✓   4 查看加锁：先设密再写正文，未授权页面与接口都不泄露内容 (5.8s)
  ✓   5 两台设备并发编辑触发版本冲突，可下载本地副本、加载云端或本地覆盖 (5.0s)
  ✓   6 中文输入法合成期间不保存半成品，结束后才提交 (2.1s)
  ✓   7 离线时保留内容并提示，恢复网络后自动补存 (944ms)
  ✓   8 主题切换写入本地存储，刷新后保持且首屏无闪烁 (280ms)
  ✓   9 保存失败后新建不会丢失现场，可重试 (559ms)
  ✓  10 桌面 1440px：浅色与深色 (1.5s)
  ✓  11 手机 390px：编辑器、底部面板与锁定页 (2.9s)
  ✓  12 窄屏 320px：不溢出、无横向滚动 (954ms)
  12 passed (31.6s)
```

覆盖细节：

- 用例 1：`GET /` 生成 12 位短码；未写入前 `GET /api/notes/{slug}` 为 404；输入含换行、缩进、Tab、emoji、超长 URL 的正文后状态变为「已保存」；刷新保持地址与内容；复制链接得到 `http://host/{slug}`；无 Cookie 的第二浏览器只读打开、复制全文、下载 `YuNote-{slug}.txt` 内容逐字节一致；清空正文保存后仍存在；非创建者无删除入口；创建者二次确认删除后旧链接显示「便签不存在」且 API 404。
- 用例 3：创建者设「仅编辑加锁」→ 弹出一次性恢复码（`XXXX-XXXX-XXXX-XXXX-XXXX`）→ 新浏览器只读（`readonly`、显示「解锁编辑」）→ 直接调用 PUT 返回 403 → 点击锁按钮提示「仅创建者可修改保护设置」→ 错误密码提示「密码不正确」→ 正确密码后解锁编辑并保存 → 第三浏览器用恢复码（小写、无分隔符）恢复管理身份并得到新恢复码 → 恢复后仍需密码解锁 → 原创建者失去删除权限。
- 用例 4：新建空白页先设查看密码（提示「首次保存时生效」，此时服务端仍无记录）→ 写入正文并保存后弹出恢复码 → 新浏览器打开：页面 HTML 不含正文、只显示锁定页、API 仅返回 `{locked:true}` 且无 `body/revision/updatedAt`、PUT 返回 403 → 解锁后可见 → 恢复码不绕过查看密码 → 修改密码错误提示「当前密码不正确」→ 改密成功后旧解锁会话立即失效 → 手动重新锁定 → 取消保护后公开可读。
- 用例 5：设备 A 保存后设备 B 基于旧 revision 保存触发 409 → 状态「版本冲突」并弹出对话框 → 下载本地副本内容为 `B1` → 加载云端后编辑器变为 `A1` 且状态「已保存」→ 设备 B 再保存 `B2` → 设备 A 冲突后选择「确认以本地覆盖」保存 `A2` → 设备 B 刷新看到 `A2`。
- 用例 6：派发 `compositionstart` + `input` 后等待 1.2s，服务端仍无记录；`compositionend` 后 700ms 内保存最终文本「你好」。
- 用例 7：`context.setOffline(true)` 后输入，状态变「离线·未同步」；恢复网络后自动补存，服务端正文为离线修改。
- 用例 9：离线状态下点击品牌新建，弹出「尚未保存成功」；离线重试仍失败且对话框保留；恢复网络后重试成功跳转到新短码，原便签内容保留。
- 用例 11：移动端 4 个图标按钮实测 ≥ 44×44px；隐藏副标题；保存状态与复制链接可见；密码弹窗贴底（面板底边与视口底部误差 ≤ 2px、宽度 ≥ 389px）；提交按钮在 844px 视口内可达。
- 用例 12：320px 视口 `scrollWidth - innerWidth ≤ 0`，无横向滚动，短码与副标题隐藏，保存状态与复制链接仍可见。

### 截图（`docs/screenshots/`）

| 文件 | 内容 |
| --- | --- |
| `desktop-1440-light.png` | 桌面 1440×900 浅色编辑态 |
| `desktop-1440-dark.png` | 桌面 1440×900 深色编辑态 |
| `desktop-protection-dialog-dark.png` | 深色保护设置弹窗（三种模式） |
| `mobile-390-light.png` | 手机 390×844 浅色编辑态 |
| `mobile-390-sheet-light.png` | 手机底部面板（保护设置，含密码显隐） |
| `mobile-390-recovery-light.png` | 手机一次性恢复码弹窗 |
| `mobile-390-lock-dark.png` | 手机深色查看锁定页 |
| `mobile-320-light.png` | 窄屏 320×568 顶栏与编辑区 |

## 4. 维护脚本套件（`tests/maintenance/run.sh`，18 个场景）

```text
$ docker build -t yunote:test --build-arg VERSION=1.0.0-alpha.1 .
$ YN_IMAGE=yunote:test bash tests/maintenance/run.sh
YuNote 维护脚本测试
  镜像：yunote:test  端口：18098  临时目录：/tmp/yunote-maint-test.igaCprgf
=== [01] 全新 Docker 安装：非 root 启动、权限正确、健康检查通过 ===
PASS  全新 Docker 安装：非 root 启动、权限正确、健康检查通过
=== [02] 目录权限无法修正：明确报错并停止执行 ===
PASS  目录权限无法修正：明确报错并停止执行
=== [03] 空库备份：四个文件齐全、notes=0、校验通过 ===
校验通过：version=1.0.0-alpha.1 created_at=2026-12-17T13:39:22Z schema=1 notes=0 db_sha256=c130e4098f22379b1c83f12a5b60c3f122a840b62a769c03fbceadc8b8769385
PASS  空库备份：四个文件齐全、notes=0、校验通过
=== [04] 容器删除重建：便签、密钥与管理身份保持有效 ===
PASS  容器删除重建：便签、密钥与管理身份保持有效
=== [05] 正常备份：四个文件齐全、清单字段完整、归档校验通过 ===
校验通过：version=1.0.0-alpha.1 created_at=2026-12-17T13:39:27Z schema=1 notes=2 db_sha256=b760205e4db733f87058f3c36dcd799bc26f9087620f0cabb77c748845b158bc
PASS  正常备份：四个文件齐全、清单字段完整、归档校验通过
=== [06] 更新正文并生成第二份备份 ===
PASS  更新正文并生成第二份备份
=== [07] 缺少 session.key：拒绝备份且无残缺成品 ===
PASS  缺少 session.key：拒绝备份且无残缺成品
=== [08] 缺少密钥的旧备份：禁止校验与常规恢复 ===
PASS  缺少密钥的旧备份：禁止校验与常规恢复
=== [09] 密钥损坏：备份与归档校验均失败 ===
PASS  密钥损坏：备份与归档校验均失败
=== [10] 数据库损坏：拒绝恢复且不影响原数据 ===
PASS  数据库损坏：拒绝恢复且不影响原数据
=== [11] 任一 SHA256 不匹配：拒绝恢复 ===
PASS  任一 SHA256 不匹配：拒绝恢复
=== [12] 恢复过程中断：识别阶段并安全恢复 ===
PASS  恢复过程中断：识别阶段并安全恢复
=== [13] 恢复后启动失败：自动回滚并验证原服务 ===
PASS  恢复后启动失败：自动回滚并验证原服务
=== [14] 恢复后样本校验失败：先确认停服再回滚 ===
PASS  恢复后样本校验失败：先确认停服再回滚
=== [15] 收到 SIGTERM 中断：自动回滚并保持原服务 ===
PASS  收到 SIGTERM 中断：自动回滚并保持原服务
=== [16] 自动回滚完成：原数据可访问、原凭据有效 ===
PASS  自动回滚完成：原数据可访问、原凭据有效
=== [17] 并发运行恢复脚本：拒绝重复执行 ===
PASS  并发运行恢复脚本：拒绝重复执行
=== [18] 正常恢复完成：原有管理凭据有效 ===
PASS  正常恢复完成：原有管理凭据有效

==================== 结果 ====================
通过：18 / 18
全部通过
```

各场景的实际断言内容：

| 场景 | 验证要点 |
| --- | --- |
| 01 全新安装 | `init.sh --local` 后健康检查 `status=ok`；容器进程 UID/GID 均为 1000；`data/`、`backups/` 为 `1000:1000` 且 700；`session.key` 为 `1000:1000`、600、64 位十六进制；`yunote.db` 已创建 |
| 02 权限无法修正 | 以 `setpriv --reuid=65534` 非 root 运行 `init.sh --local`，数据目录属主为 `65534:65534` 且无法 `chown`：脚本输出明确错误（含 `1000:1000` 要求），返回非零，未创建或改动任何容器 |
| 03 空库备份 | 归档权限 600、`backups/` 权限 700；归档只含四个文件；`notes=0` 且校验通过 |
| 04 容器重建 | 创建普通与查看加锁便签后 `docker rm -f` 再 `init.sh --local`：`session.key` 哈希不变、UID 仍为 1000、正文与创建者 Cookie 有效、查看加锁需密码解锁、数据库校验通过 |
| 05 正常备份 | 清单 8 个必需字段非空、`backup_format_version=2`、`notes=2`、`sample_note_sha256` 为 64 位十六进制；`verify-backup.sh` 通过；输出不含会话密钥正文 |
| 06 第二份备份 | 修改正文后再次备份，`notes=2`（新增/更新不改变便签数） |
| 07 缺少密钥 | 移走运行中容器的 `session.key` 后备份返回非零并说明原因；归档数量不增加、无 `.incomplete-*` 残留；服务与数据不受影响 |
| 08 旧备份缺密钥 | 构造缺少 `session.key` 的归档：`verify-backup.sh` 与 `restore.sh` 均返回非零并说明缺少密钥；容器启动时间与数据库哈希不变 |
| 09 密钥损坏 | 运行中密钥被改为非法内容时备份失败；归档内密钥被篡改且同步更新清单哈希后校验失败并说明 `session.key` 格式无效；恢复被拒且服务未重启 |
| 10 数据库损坏 | 归档内数据库被替换为非 SQLite 文件并同步更新清单哈希：校验与恢复均失败；容器启动时间与数据哈希不变；不残留阶段记录；原便签仍可访问 |
| 11 SHA256 不匹配 | 清单 `db_sha256` 改为全 0：校验与恢复均失败并说明 SHA256 不匹配；服务未停、数据未改 |
| 12 恢复中断 | `YN_TEST_CRASH_AT=replace` 在数据替换后 `kill -9`：命令非零退出、留下 `phase=replace` 阶段记录与维护日志；再次执行 `restore.sh` 自动识别并从安全备份回滚后继续完成恢复，恢复后归档 A 内容可读、加锁便签可解锁、阶段记录清除、安全备份保留 |
| 13 启动失败回滚 | `YN_TEST_FAIL_START=1`：命令返回非零、执行自动回滚；容器运行、健康检查通过、数据为操作前的 v2、原解锁凭据有效；失败记录含 `failed_phase=start`、`rollback=success`；安全备份保留、阶段记录清除 |
| 14 样本校验失败回滚 | `YN_TEST_FAIL_VERIFY=1`：命令返回非零；维护日志中 `rollback stop-confirmed` 位于回滚前，确认先停服再回滚；回滚后容器运行、数据为 v2 |
| 15 SIGTERM 中断 | 恢复停在 `start` 阶段时发送 `SIGTERM`：命令返回非零并记录「收到中断信号」，自动回滚；容器运行、数据为 v2、阶段记录清除 |
| 16 自动回滚结果 | 回滚后健康检查通过、普通与加锁便签均为 v2、查看加锁可重新解锁、`notes=2`、安全备份仍在 |
| 17 并发恢复 | 第一个恢复停在 `precheck` 时启动第二个：第二个立即被拒绝并提示已有维护操作在进行；第一个正常完成并恢复为 v1 |
| 18 正常恢复 | 恢复归档 A 成功；健康检查通过；原有创建者 Cookie 可继续读取、加锁便签可解锁；`notes=2`；阶段记录清除；`data/` 属主 `1000:1000`、`session.key` 权限 600 且内容与归档一致 |

## 5. CI 步骤本地模拟

在 `/tmp/ci-sim` 复制源码（排除 `node_modules`、`data`、`backups` 等），使用 `.ci-data` 专用数据目录、端口 `18099`、镜像 `yunote:test`，按 `.github/workflows/ci.yml` 的 `docker` 作业顺序逐条执行：

```text
$ mkdir -p .ci-data backups && chown -R 1000:1000 .ci-data backups && chmod 700 .ci-data backups
$ bash ./scripts/init.sh --local
已生成 /tmp/ci-sim/.ci-data/session.key
YuNote 已启动：http://127.0.0.1:18099 （健康检查通过）
{"status":"ok","version":"1.0.0-alpha.1"}

$ docker exec yunote id -u          # 1000
$ docker exec yunote stat -c '%a' /app/data/session.key   # 600
$ docker rm -f yunote && bash ./scripts/init.sh --local
保留已有 /tmp/ci-sim/.ci-data/session.key
YuNote 已启动：http://127.0.0.1:18099 （健康检查通过）
ok slug=p3jncuekzpqm revision=1        # 重建后原管理凭据仍可写入

$ bash ./scripts/backup.sh
备份完成：/tmp/ci-sim/backups/yunote-20261217-214030.tar.gz
  版本：1.0.0-alpha.1  格式：v2  便签数：1  创建时间：2026-12-17T13:40:30Z
  db_sha256：88996fced945a4d7b2e3c28a7b36c3017b6d8645dab30e023a106ca4082b3638
$ bash ./scripts/verify-backup.sh ...
校验通过：version=1.0.0-alpha.1 created_at=2026-12-17T13:40:30Z schema=1 notes=1 db_sha256=88996fced945a4d7b2e3c28a7b36c3017b6d8645dab30e023a106ca4082b3638
$ python3 tests/maintenance/note_client.py update ... 'ci 恢复测试便签'   # ok
$ bash ./scripts/restore.sh ...
恢复成功：已应用 yunote-20261217-214030.tar.gz
  便签数：1  备份创建时间：2026-12-17T13:40:30Z
  恢复前安全备份：/tmp/ci-sim/backups/pre-restore-20261217-214032.tar.gz（请保留）
ok slug=p3jncuekzpqm revision=1        # 恢复后正文回到备份版本，创建者凭据仍有效
CI_DRILL_OK
```

`docker compose config -q` 通过；镜像以 `uid=1000` 运行，根文件系统 `read_only: true`，仅 `data/` 可写。

## 6. 开发与验证中发现并修复的问题

| 问题 | 原因 | 修复 |
| --- | --- | --- |
| 校验摘要打印成 `schema=$(vschema)` | `lib.sh` 中字符串引号写法导致变量未展开 | 改为 `${vschema}`，并补测试断言 |
| 预检失败后遗留 `backups/.maintenance/active`，后续备份被拒、恢复误判为未完成操作 | `restore.sh` 预检中的 `yn_die` 直接 `exit 1`，绕过状态清理与失败记录 | 预检与停服中止统一走 `rollback_and_exit`；数据未替换时清除阶段记录并写入失败记录（`not-needed` 或 `service-restarted`） |
| 维护套件断言失败仍显示 PASS | `if ( set -Eeuo pipefail; "$@" )` 让 bash 在条件上下文关闭子 shell 的 `errexit`，`fail` 返回 1 未终止用例 | 改为独立子 shell 执行并显式读取退出码；用故意失败的断言验证返回非零；重跑 18/18 且 0 条断言失败 |
| 维护套件用例 06 读不到第二份备份的 `notes` | 命令替换中的 `sed` 管道写法错误 | 改为 `tar -xzf ... -O manifest.txt \| sed ...` |
| 维护套件用例 18 比较 `session.key` 哈希不一致 | 直接对文件 `sha256sum` 包含换行，归档提取用 `tr -d` 去掉了换行 | 两侧统一 `tr -d '\r\n'` 后再计算哈希 |
| 新建时直接设查看密码后首次保存返回 403 `locked` | 创建接口只建了创建者会话，没有建解锁会话 | `POST /api/notes` 在 `lockMode != none` 时同时创建 12 小时解锁会话并下发 Cookie，Go 测试与 E2E 均覆盖 |
| 空白新建页点击锁按钮提示「仅创建者可修改」 | 前端把 `isOwner=false`（尚未创建）当成无权 | 仅在便签已存在时校验 `isOwner` |
| 备份校验报 `readonly database` | 只读打开时仍注入 WAL 写 pragma | 快照校验使用 `mode=ro&immutable=1` |
| `verify-backup.sh` 容器内读取临时目录被拒 | `mktemp -d` 为 0700 且校验容器以 uid 1000 运行 | 校验容器以 `--user 0:0` 只读挂载运行（后续改为由 `lib.sh` 统一封装，root 时以 1000:1000 运行并同步目录权限） |
| 深色主题切换瞬间文字与背景不同步 | `body` 上同时过渡 `background-color` 与 `color` | 去掉过渡，主题即时切换，首屏由 `theme-init.js` 预先设定 |
| `PasswordField` 的 `id` 落在包裹 div 上 | 组件未声明 `id` prop，属性透传 | 声明 `id` 并绑定到 `input` |

测试过程记录（未通过的中间轮次也如实保留）：

- 第 1 轮维护套件（17 个场景）：15/17，通过 15，失败 2（用例 06 测试管道错误、用例 17 哈希比较含换行）；同时用例 09/10 打印了断言失败但未被计数，暴露出套件 `errexit` 失效问题。
- 第 2 轮（17 个场景）：17/17，但用例 09 仍因上一用例预检失败遗留阶段记录而先触发一次备份拒绝，且断言失败仍未计入。
- 第 3 轮（新增 SIGTERM 场景，18 个场景）：名义 18/18，但用例 09/10 仍有 2 条未计数的断言失败。
- 第 4 轮（修复 `restore.sh` 状态清理与套件退出码后）：**18/18，0 条断言失败**。

## 7. 未验证项与已知限制

以下内容因沙箱条件限制**未实际执行**，部署前请在目标环境补测：

1. **GitHub Actions 真实运行**：`ci.yml`、`release.yml` 仅通过 YAML 解析检查；未推送仓库，未在 GitHub Runner 上实际触发。已在本地按 `ci.yml` 的 `docker` 作业顺序完整模拟（`init.sh --local`、UID/GID/权限校验、容器重建持久化、备份/校验/恢复演练、维护套件 18 场景），但 GitHub 托管 Runner 的 `sudo -E` 环境、`actions/*` 步骤与 `release.yml` 的 GHCR 推送/Environment 审批/标签保护未验证。
2. **iPhone Safari / Android 真机**：未在真实设备上测试；已用 Playwright `iPhone 13` 设备参数（390×844、DPR 3、触屏、移动 UA）模拟布局、底部面板与 44px 触控区域。真机软键盘弹出时的可视视口与安全区（`env(safe-area-inset-bottom)`）需真机复核。
3. **宝塔 Nginx 实际加载与 HTTPS 反代**：沙箱未安装 Nginx/宝塔面板，`deploy/nginx-yunote.conf` 未用 `nginx -t` 实测；HTTPS 反代后的 `Secure` Cookie、`X-Forwarded-Proto` 信任链未在真实反代后端到端验证（单元测试覆盖可信代理 IP 解析与同源校验逻辑）。
4. **Cloudflare 代理与缓存绕过**：未在 Cloudflare 账号实测，仅依据响应头 `Cache-Control: no-store` 与文档化 Bypass Cache 规则。
5. **实际断电与磁盘写满**：进程强杀用 `kill -9`（`YN_TEST_CRASH_AT=replace`）模拟，中断用 `SIGTERM` 模拟，启动失败与样本校验失败用环境变量注入；未做真实断电、内核崩溃或磁盘写满测试，`precheck` 中磁盘空间不足分支仅经代码审查。
6. **回滚本身失败的路径**：`rollback_and_exit` 中回滚失败时保留恢复材料、输出人工恢复步骤并返回 2 的分支经代码审查，未注入故障实际触发。
7. **macOS 兼容性**：脚本提供 `shasum -a 256` 回退，但仅在 Linux 上运行验证。
8. **旧站数据**：按需求未导入、未访问正式站，旧链接在空库中返回「便签不存在」，未做旧数据迁移测试。
