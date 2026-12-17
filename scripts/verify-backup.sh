#!/usr/bin/env bash
# 校验备份归档：结构、清单、SHA256、密钥格式、报告一致性、SQLite 完整性、
# 表结构、schema 版本、便签数量与样本便签摘要。
# 用法：./scripts/verify-backup.sh <备份归档.tar.gz>
set -Eeuo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
cd "$YN_ROOT"

ARCHIVE="${1:-}"
[ -n "$ARCHIVE" ] || yn_die "用法: verify-backup.sh <备份归档.tar.gz>"
[ -f "$ARCHIVE" ] || yn_die "备份不存在：$ARCHIVE"

# 独立调用时加共享锁；被 backup.sh / restore.sh 调用时已持有互斥锁。
if [ -z "${YN_LOCK_HELD:-}" ]; then
  yn_lock shared
fi

TMP="$(mktemp -d "${YN_TMPDIR:-/tmp}/yunote-verify.XXXXXXXX")"
chmod 700 "$TMP"
cleanup() {
  local rc=$?
  trap - EXIT
  rm -rf "$TMP" || true
  exit "$rc"
}
trap cleanup EXIT

yn_verify_archive "$ARCHIVE" "$TMP"
