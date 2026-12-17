#!/usr/bin/env bash
# 回滚：从指定备份归档恢复，并可同时切换回旧镜像标签。
#
# 实际恢复流程、互斥锁、失败自动回滚与阶段记录全部由 restore.sh 完成；
# 指定旧镜像时通过 YN_IMAGE 让 compose 在恢复成功后用旧镜像重建容器。
# 用法：./scripts/rollback.sh <备份归档.tar.gz> [旧镜像标签]
set -Eeuo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
cd "$YN_ROOT"

ARCHIVE="${1:-}"
[ -n "$ARCHIVE" ] || yn_die "用法: rollback.sh <备份归档.tar.gz> [旧镜像标签]"
IMAGE="${2:-}"

if [ -n "$IMAGE" ]; then
  export YN_IMAGE="$IMAGE"
  yn_say "回滚目标镜像：$IMAGE"
fi

exec "$YN_ROOT/scripts/restore.sh" "$ARCHIVE"
