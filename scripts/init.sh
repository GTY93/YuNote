#!/usr/bin/env bash
# 首次初始化 / 重新启动：准备 .env、数据目录、会话密钥，严格校验所有权与权限后启动。
#
# 容器以非 root 用户 1000:1000 运行，数据目录必须属于 1000:1000 且权限 700，
# session.key 权限 600。无法修正或验证失败时明确报错并退出（不会启动容器）。
#
# 用法：
#   ./scripts/init.sh            # 拉取镜像并启动（部署默认）
#   ./scripts/init.sh --local    # 使用本地已有镜像，不拉取（CI / 离线）
#   ./scripts/init.sh --build    # 本地构建镜像并启动
set -Eeuo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
cd "$YN_ROOT"

MODE="image"
case "${1:-}" in
  --build) MODE="build" ;;
  --local) MODE="local" ;;
  "") ;;
  *) yn_die "未知参数：$1（可用：--build / --local）" ;;
esac

DATA_DIR="$(yn_host_data)"
BACKUP_DIR="$(yn_backups_dir)"

if [ ! -f .env ]; then
  cp .env.example .env
  chmod 600 .env
  yn_say "已生成 .env（来自 .env.example），请按实际环境检查 YN_PUBLIC_ORIGIN / YN_TRUSTED_PROXIES / YN_PORT"
fi

if ! mkdir -p "$DATA_DIR" "$BACKUP_DIR"; then
  yn_die "无法创建数据目录 $DATA_DIR 或备份目录 $BACKUP_DIR"
fi

# 会话密钥：只在缺失时生成，已有值绝不覆盖
if [ ! -s "$DATA_DIR/session.key" ]; then
  if ! ( umask 077
    head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$DATA_DIR/session.key"
    printf '\n' >>"$DATA_DIR/session.key"
  ); then
    yn_die "无法生成 $DATA_DIR/session.key"
  fi
  yn_say "已生成 $DATA_DIR/session.key"
else
  yn_say "保留已有 $DATA_DIR/session.key"
fi

if ! tr -d '\r\n' <"$DATA_DIR/session.key" | grep -Eq '^[0-9a-f]{64}$'; then
  yn_die "$DATA_DIR/session.key 格式无效（应为 64 位十六进制）；不会自动覆盖已有密钥，请从备份恢复该文件"
fi

# 权限修正：非 root 无法 chown 时必须明确失败，不能静默忽略
if [ "$(id -u)" = "0" ]; then
  if ! chown -R 1000:1000 "$DATA_DIR" "$BACKUP_DIR"; then
    yn_die "无法将 $DATA_DIR / $BACKUP_DIR 的所有权修正为 1000:1000"
  fi
fi
if ! chmod 700 "$DATA_DIR" "$BACKUP_DIR"; then
  yn_die "无法设置 $DATA_DIR / $BACKUP_DIR 权限为 700"
fi
if ! chmod 600 "$DATA_DIR/session.key"; then
  yn_die "无法设置 $DATA_DIR/session.key 权限为 600"
fi

# 严格验证（逐项检查，任何一项不满足都立即退出）
dir_owner="$(stat -c '%u:%g' "$DATA_DIR" 2>/dev/null || echo unknown)"
dir_mode="$(stat -c '%a' "$DATA_DIR" 2>/dev/null || echo unknown)"
key_owner="$(stat -c '%u:%g' "$DATA_DIR/session.key" 2>/dev/null || echo unknown)"
key_mode="$(stat -c '%a' "$DATA_DIR/session.key" 2>/dev/null || echo unknown)"
backup_owner="$(stat -c '%u:%g' "$BACKUP_DIR" 2>/dev/null || echo unknown)"
backup_mode="$(stat -c '%a' "$BACKUP_DIR" 2>/dev/null || echo unknown)"

if [ "$dir_owner" != "1000:1000" ]; then
  yn_die "数据目录 $DATA_DIR 的所有者是 ${dir_owner}，容器需要 1000:1000。请以 root 执行 chown -R 1000:1000 $DATA_DIR 后重试"
fi
if [ "$dir_mode" != "700" ]; then
  yn_die "数据目录 $DATA_DIR 权限为 ${dir_mode}，应为 700"
fi
if [ "$key_owner" != "1000:1000" ] || [ "$key_mode" != "600" ]; then
  yn_die "session.key 权限不正确（所有者 ${key_owner}，权限 ${key_mode}），应为 1000:1000 与 600"
fi
if [ "$backup_owner" != "1000:1000" ] || [ "$backup_mode" != "700" ]; then
  yn_die "备份目录 $BACKUP_DIR 权限不正确（所有者 ${backup_owner}，权限 ${backup_mode}），应为 1000:1000 与 700"
fi

case "$MODE" in
  build)
    docker compose up -d --build
    ;;
  local)
    docker compose up -d --no-build
    ;;
  image)
    if ! docker compose pull; then
      LOCAL_IMAGE="$(yn_image)"
      if docker image inspect "$LOCAL_IMAGE" >/dev/null 2>&1; then
        yn_say "镜像拉取失败，使用本地已有镜像 $LOCAL_IMAGE 继续"
      else
        yn_die "镜像拉取失败且本地不存在，请检查网络或改用 --build"
      fi
    fi
    docker compose up -d --no-build
    ;;
esac

if yn_wait_health; then
  PORT="$(yn_port)"
  yn_say "YuNote 已启动：http://127.0.0.1:${PORT} （健康检查通过）"
  yn_say "$(curl -fsS "http://127.0.0.1:${PORT}/api/health")"
  exit 0
fi
yn_err "启动超时，请查看：docker compose logs yunote"
exit 1
