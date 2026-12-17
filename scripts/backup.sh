#!/usr/bin/env bash
# 在线一致性备份：容器内 VACUUM INTO 快照 + 会话密钥 + 清单 + 校验报告。
#
# 产物：backups/yunote-<时间戳>.tar.gz（权限 600，备份目录 700）
# 归档必须包含四个非空文件：yunote.db / session.key / manifest.txt / report.json
# 先写临时归档并通过完整校验，再在同一文件系统内原子重命名；失败不留残缺成品。
set -Eeuo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
cd "$YN_ROOT"

umask 077
yn_lock exclusive

if yn_state_exists; then
  yn_die "检测到上次未完成的恢复操作（阶段：$(yn_state_read phase || echo 未知)），请先重新运行 scripts/restore.sh 完成自动恢复后再备份"
fi

[ -f "$YN_ROOT/docker-compose.yml" ] || yn_die "缺少 docker-compose.yml，请在项目根目录运行"
DATA_DIR="$(yn_host_data)"
[ -d "$DATA_DIR" ] || yn_die "数据目录不存在：$DATA_DIR"
if ! yn_running; then
  yn_die "YuNote 容器未运行，无法创建在线一致快照（请先执行 scripts/init.sh）"
fi

BACKUP_DIR="$(yn_backups_dir)"
yn_ensure_dirs || yn_die "无法准备备份目录：$BACKUP_DIR"

STAMP="$(yn_stamp)"
TMP="$(mktemp -d "${YN_TMPDIR:-/tmp}/yunote-backup.XXXXXXXX")"
chmod 700 "$TMP"
TMP_ARCHIVE=""
SNAP_IN_CONTAINER="/app/data/.snapshot-$STAMP.db"

cleanup() {
  local rc=$?
  trap - EXIT
  if [ -n "${TMP:-}" ] && [ -d "$TMP" ]; then rm -rf "$TMP" || true; fi
  if [ -n "${TMP_ARCHIVE:-}" ] && [ -f "$TMP_ARCHIVE" ]; then rm -f "$TMP_ARCHIVE" || true; fi
  yn_compose exec -T yunote rm -f "$SNAP_IN_CONTAINER" >/dev/null 2>&1 || true
  exit "$rc"
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
# 1) 版本与在线快照
# ---------------------------------------------------------------------------
VERSION="$(yn_compose exec -T yunote /app/yunote -version 2>/dev/null | tr -d '[:space:]' || true)"
[ -n "$VERSION" ] || yn_die "无法获取运行中的 YuNote 版本"

if ! yn_compose exec -T yunote /app/yunote -backup "$SNAP_IN_CONTAINER" >"$TMP/report.json" 2>"$TMP/backup.err"; then
  cat "$TMP/backup.err" >&2 || true
  yn_die "容器内创建快照失败"
fi
[ -s "$TMP/report.json" ] || yn_die "快照报告为空"
if ! yn_compose cp "yunote:$SNAP_IN_CONTAINER" "$TMP/yunote.db" >/dev/null 2>&1; then
  yn_die "无法从容器取回快照文件"
fi
[ -s "$TMP/yunote.db" ] || yn_die "快照文件为空"

# ---------------------------------------------------------------------------
# 2) 会话密钥（缺失即拒绝，不再降级打包）
# ---------------------------------------------------------------------------
if ! yn_compose cp "yunote:/app/data/session.key" "$TMP/session.key" >/dev/null 2>&1; then
  yn_die "缺少 session.key，拒绝创建备份（没有会话密钥的备份无法恢复原有登录与管理凭据）"
fi
[ -s "$TMP/session.key" ] || yn_die "session.key 为空，拒绝创建备份"
if ! tr -d '\r\n' <"$TMP/session.key" | grep -Eq '^[0-9a-f]{64}$'; then
  yn_die "session.key 格式无效，拒绝创建备份"
fi

# ---------------------------------------------------------------------------
# 3) 校验报告字段并生成清单
# ---------------------------------------------------------------------------
if [ "$(yn_json_bool "$TMP/report.json" ok)" != "true" ]; then
  yn_die "快照校验未通过：$(yn_json_str "$TMP/report.json" error)"
fi
[ "$(yn_json_str "$TMP/report.json" integrity)" = "ok" ] || yn_die "快照完整性检查未通过"
NOTES="$(yn_json_num "$TMP/report.json" notes)"
SCHEMA="$(yn_json_str "$TMP/report.json" schemaVersion)"
SAMPLE_ID="$(yn_json_num "$TMP/report.json" sampleNoteId)"
SAMPLE_SHA="$(yn_json_str "$TMP/report.json" sampleNoteSha256)"
[ -n "$NOTES" ] || yn_die "校验报告缺少 notes"
[ -n "$SCHEMA" ] || yn_die "校验报告缺少 schemaVersion"
[ -n "$SAMPLE_ID" ] || yn_die "校验报告缺少 sampleNoteId"
if [ "$NOTES" != "0" ] && [ -z "$SAMPLE_SHA" ]; then
  yn_die "校验报告缺少 sampleNoteSha256"
fi

DB_SHA="$(sha256_of "$TMP/yunote.db")"
KEY_SHA="$(sha256_of "$TMP/session.key")"
REPORT_SHA="$(sha256_of "$TMP/report.json")"
CREATED_AT="$(yn_now_iso)"

cat >"$TMP/manifest.txt" <<EOF
version=${VERSION}
backup_format_version=${YN_BACKUP_FORMAT_VERSION}
created_at=${CREATED_AT}
schema_version=${SCHEMA}
notes=${NOTES}
db_sha256=${DB_SHA}
session_key_sha256=${KEY_SHA}
report_sha256=${REPORT_SHA}
sample_note_id=${SAMPLE_ID}
sample_note_sha256=${SAMPLE_SHA}
EOF
chmod 600 "$TMP/manifest.txt"

# ---------------------------------------------------------------------------
# 4) 临时归档 → 完整校验 → 原子重命名
# ---------------------------------------------------------------------------
TMP_ARCHIVE="$BACKUP_DIR/.incomplete-$STAMP-$$.tar.gz"
tar -czf "$TMP_ARCHIVE" -C "$TMP" yunote.db session.key manifest.txt report.json
chmod 600 "$TMP_ARCHIVE"

if ! yn_verify_archive "$TMP_ARCHIVE" "$TMP/verify" >/dev/null; then
  rm -f "$TMP_ARCHIVE"
  TMP_ARCHIVE=""
  yn_die "新备份归档校验失败，已清理不完整产物，已有备份未受影响"
fi

FINAL="$BACKUP_DIR/yunote-$STAMP.tar.gz"
if [ -e "$FINAL" ]; then
  FINAL="$BACKUP_DIR/yunote-$STAMP-$$.tar.gz"
fi
mv -f "$TMP_ARCHIVE" "$FINAL"
TMP_ARCHIVE=""
chmod 600 "$FINAL"

yn_journal "backup-ok file=$FINAL version=$VERSION notes=$NOTES db_sha256=$DB_SHA"
yn_say "备份完成：$FINAL"
yn_say "  版本：$VERSION  格式：v${YN_BACKUP_FORMAT_VERSION}  便签数：$NOTES  创建时间：$CREATED_AT"
yn_say "  db_sha256：$DB_SHA"
