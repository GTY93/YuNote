#!/usr/bin/env bash
# 从备份归档恢复（带互斥锁、预检、安全备份、失败自动回滚与持久化阶段记录）。
#
# 流程：加锁 → 识别未完成操作 → 预检（解压校验、磁盘空间）→ 停服并确认 →
#       完整安全备份并验证 → 替换数据 → 启动并等待健康 → 数据库/样本校验 → 成功
# 任何替换数据后的失败或中断都会先停服确认，再自动回滚到安全备份；即使回滚成功，
# 本命令仍返回非零状态。回滚失败时保留恢复材料并输出人工恢复步骤。
#
# 用法：./scripts/restore.sh <备份归档.tar.gz>
set -Eeuo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"
cd "$YN_ROOT"

ARCHIVE=""
OP="restore"
STAMP=""
STARTED_AT=""
WORK=""
EXTRACT=""
MF=""
SAFETY=""
PHASE=""
DATA_REPLACED=0
DATA_DIR=""
BACKUP_DIR=""

# ---------------------------------------------------------------------------
# 基础辅助
# ---------------------------------------------------------------------------

cleanup_exit() {
  local rc=$?
  trap - EXIT
  if [ -n "${WORK:-}" ] && [ -d "$WORK" ]; then rm -rf "$WORK" || true; fi
  exit "$rc"
}

set_phase() {
  PHASE="$1"
  yn_state_write "op=$OP" "phase=$PHASE" "started_at=$STARTED_AT" "archive=$ARCHIVE" "safety=$SAFETY" "pid=$$"
  yn_journal "op=$OP phase=$PHASE archive=$ARCHIVE"
}

# 测试注入：仅当显式设置 YN_TEST_PAUSE_AT 时在对应阶段暂停，用于验证并发锁。
test_pause() {
  if [ "${YN_TEST_PAUSE_AT:-}" = "$PHASE" ]; then
    sleep "${YN_TEST_PAUSE_SECONDS:-5}"
  fi
}

# 启动服务；测试可用 YN_TEST_FAIL_START=1 注入启动失败（仅作用于 start 阶段）。
start_service_phase() {
  if [ "$PHASE" = "start" ] && [ "${YN_TEST_FAIL_START:-}" = "1" ]; then
    yn_err "（测试注入）模拟启动失败"
    return 1
  fi
  yn_start_service
}

# 在运行中的容器内校验实时数据库；测试可用 YN_TEST_FAIL_VERIFY=1 注入校验失败。
verify_live() {
  if [ "$PHASE" = "verify" ] && [ "${YN_TEST_FAIL_VERIFY:-}" = "1" ]; then
    yn_err "（测试注入）模拟恢复后样本校验失败"
    return 1
  fi
  local out
  out="$(yn_compose exec -T yunote /app/yunote -verify-backup /app/data/yunote.db 2>/dev/null)" || {
    yn_err "恢复后数据库校验命令失败"
    return 1
  }
  printf '%s' "$out" | grep -q '"ok": true' || {
    yn_err "恢复后数据库校验未通过"
    return 1
  }
  printf '%s\n' "$out"
}

write_failure_record() { # phase reason rollback_result
  local phase="$1" reason="$2" result="$3" rec
  rec="$BACKUP_DIR/failed-$OP-$STAMP.log"
  ( umask 077
    {
      printf 'time=%s\n' "$(yn_now_iso)"
      printf 'op=%s\n' "$OP"
      printf 'archive=%s\n' "$ARCHIVE"
      printf 'failed_phase=%s\n' "$phase"
      printf 'reason=%s\n' "$reason"
      printf 'safety_backup=%s\n' "${SAFETY:-none}"
      printf 'rollback=%s\n' "$result"
      printf 'data_replaced=%s\n' "$DATA_REPLACED"
    } >"$rec"
  ) || true
  chmod 600 "$rec" 2>/dev/null || true
  yn_journal "failure op=$OP failed_phase=$phase reason=$reason rollback=$result record=$rec"
}

# ---------------------------------------------------------------------------
# 数据替换与回滚
# ---------------------------------------------------------------------------

# replace_data <srcdir> — 用源目录中的 yunote.db / session.key（及存在的 -wal）
# 原子替换数据目录内容，清理不匹配的 -wal/-shm 与遗留快照，并恢复权限。
replace_data() {
  local src="$1" data="$DATA_DIR"
  [ -d "$data" ] || { yn_err "数据目录不存在：$data"; return 1; }
  [ -s "$src/yunote.db" ] || { yn_err "待恢复的 yunote.db 缺失或为空"; return 1; }
  [ -s "$src/session.key" ] || { yn_err "待恢复的 session.key 缺失或为空"; return 1; }

  rm -f "$data/yunote.db-wal" "$data/yunote.db-shm" || return 1
  rm -f "$data"/.snapshot-*.db "$data"/.yunote.db*.new "$data"/.session.key.new 2>/dev/null || true

  cp -f "$src/yunote.db" "$data/.yunote.db.new" || return 1
  cp -f "$src/session.key" "$data/.session.key.new" || return 1
  if [ -f "$src/yunote.db-wal" ] && [ -s "$src/yunote.db-wal" ]; then
    cp -f "$src/yunote.db-wal" "$data/.yunote.db-wal.new" || return 1
  fi
  mv -f "$data/.yunote.db.new" "$data/yunote.db" || return 1
  mv -f "$data/.session.key.new" "$data/session.key" || return 1
  if [ -f "$data/.yunote.db-wal.new" ]; then
    mv -f "$data/.yunote.db-wal.new" "$data/yunote.db-wal" || return 1
  fi
  yn_fix_data_perms || return 1
  return 0
}

# rollback_apply <safety_archive> — 停服确认后把安全备份恢复到数据目录并验证。
rollback_apply() {
  local safety="$1" rdir out
  rdir="$WORK/rollback"
  rm -rf "$rdir"
  if ! yn_extract_safety "$safety" "$rdir"; then
    yn_err "回滚：无法安全解压安全备份"
    return 1
  fi
  if [ ! -s "$rdir/data/yunote.db" ] || [ ! -s "$rdir/data/session.key" ]; then
    yn_err "回滚：安全备份内容不完整"
    return 1
  fi
  if ! yn_verify_db "$rdir/data/yunote.db" >/dev/null 2>"$WORK/rollback-verify.err"; then
    cat "$WORK/rollback-verify.err" >&2 || true
    yn_err "回滚：安全备份数据库校验失败"
    return 1
  fi
  if ! yn_stop_service; then
    yn_err "回滚：无法确认容器已停止"
    return 1
  fi
  yn_journal "rollback stop-confirmed"
  if ! replace_data "$rdir/data"; then
    yn_err "回滚：替换数据失败"
    return 1
  fi
  if ! yn_start_service; then
    yn_err "回滚：启动服务失败"
    return 1
  fi
  if ! yn_wait_health; then
    yn_err "回滚：健康检查超时"
    return 1
  fi
  if ! out="$(yn_compose exec -T yunote /app/yunote -verify-backup /app/data/yunote.db 2>/dev/null)"; then
    yn_err "回滚：数据库校验命令失败"
    return 1
  fi
  if ! printf '%s' "$out" | grep -q '"ok": true'; then
    yn_err "回滚：数据库校验未通过"
    return 1
  fi
  yn_journal "rollback-ok"
  return 0
}

# rollback_and_exit <reason> — 记录失败并回滚，始终以非零状态退出。
rollback_and_exit() {
  local reason="$1" failed_phase="$PHASE"
  trap - ERR INT TERM HUP

  yn_err "恢复失败（阶段：${failed_phase}）：${reason}"
  yn_journal "rollback-start failed_phase=$failed_phase reason=$reason"

  if [ "$DATA_REPLACED" = "0" ]; then
    local result="not-needed"
    if ! yn_running; then
      if [ "$failed_phase" = "precheck" ] || [ "$failed_phase" = "stop" ] || [ "$failed_phase" = "backup" ]; then
        if yn_start_service && yn_wait_health; then
          result="service-restarted"
        else
          result="service-restart-failed"
        fi
      fi
    fi
    write_failure_record "$failed_phase" "$reason" "$result"
    # 数据尚未替换：清除阶段记录，避免下一次维护被误判为未完成操作
    yn_state_clear
    if [ "$result" = "service-restart-failed" ]; then
      yn_err "原服务未能重新启动，请检查：docker compose logs yunote"
    else
      yn_err "数据未被修改。安全备份：${SAFETY:-无}"
    fi
    exit 1
  fi

  if [ -z "$SAFETY" ] || [ ! -f "$SAFETY" ]; then
    yn_err "找不到恢复前的安全备份，无法自动回滚；请人工检查 $DATA_DIR 与 $BACKUP_DIR"
    write_failure_record "$failed_phase" "$reason" "failed-no-safety-backup"
    exit 1
  fi

  set_phase rollback
  if rollback_apply "$SAFETY"; then
    write_failure_record "$failed_phase" "$reason" "success"
    yn_state_clear
    yn_err "已自动回滚到恢复前的数据，原服务已重新启动并通过校验。"
    yn_err "安全备份保留在：$SAFETY"
    exit 1
  fi

  # 回滚失败：保留恢复材料与安全备份，输出人工恢复步骤
  local keep="$BACKUP_DIR/recovery-$STAMP"
  mkdir -p "$keep" || true
  chmod 700 "$keep" 2>/dev/null || true
  if [ -n "${WORK:-}" ] && [ -d "$WORK" ]; then
    cp -a "$WORK/." "$keep/" 2>/dev/null || true
  fi
  write_failure_record "$failed_phase" "$reason" "failed"
  set_phase rollback_failed
  yn_err "自动回滚失败！恢复材料已保留在：$keep"
  yn_err "安全备份保留在：$SAFETY"
  yn_err "人工恢复步骤："
  yn_err "  1) docker compose stop yunote"
  yn_err "  2) 解压 $SAFETY 到临时目录，确认 data/yunote.db 与 data/session.key 存在"
  yn_err "  3) 用解压出的 yunote.db、session.key（及存在的 yunote.db-wal）替换 $DATA_DIR 中同名文件，并删除不匹配的 -wal/-shm"
  yn_err "  4) chown -R 1000:1000 $DATA_DIR && chmod 700 $DATA_DIR && chmod 600 $DATA_DIR/yunote.db $DATA_DIR/session.key"
  yn_err "  5) docker compose up -d yunote && curl -fsS http://127.0.0.1:$(yn_port)/api/health"
  yn_err "  6) docker compose exec yunote /app/yunote -verify-backup /app/data/yunote.db"
  exit 2
}

on_err() {
  local line="${1:-?}" code="${2:-1}"
  trap - ERR INT TERM HUP
  rollback_and_exit "命令执行失败（第 ${line} 行，退出码 ${code}）"
}

on_signal() {
  local sig="$1"
  trap - ERR INT TERM HUP
  rollback_and_exit "收到中断信号 ${sig}"
}

# ---------------------------------------------------------------------------
# 未完成操作恢复
# ---------------------------------------------------------------------------

recover_incomplete() {
  yn_state_exists || return 0
  local op phase safety
  op="$(yn_state_read op || true)"
  phase="$(yn_state_read phase || true)"
  safety="$(yn_state_read safety || true)"

  yn_say "检测到上次未完成的维护操作：op=${op:-?} phase=${phase:-?}，先进行安全恢复..."
  case "$phase" in
    precheck | stop | backup)
      if [ "$op" = "restore" ] && ! yn_running; then
        if ! yn_start_service || ! yn_wait_health; then
          yn_err "上次操作中断后服务未能启动，请检查 docker compose logs yunote"
          return 1
        fi
      fi
      yn_journal "recover-incomplete op=$op phase=$phase result=no-data-change"
      yn_state_clear
      yn_say "上次操作在替换数据前中断，数据未被修改，服务已确认运行。"
      return 0
      ;;
    replace | start | verify | rollback | rollback_failed)
      if [ -z "$safety" ] || [ ! -f "$safety" ]; then
        yn_err "上次操作在 ${phase} 阶段中断，但安全备份（${safety:-未知}）不存在，无法自动恢复；请人工处理，不要删除 $BACKUP_DIR 下任何文件"
        return 1
      fi
      if [ -z "$WORK" ]; then
        WORK="$(mktemp -d "${YN_TMPDIR:-/tmp}/yunote-recover.XXXXXXXX")"
        chmod 700 "$WORK"
      fi
      yn_say "上次操作在 ${phase} 阶段中断，正在从安全备份 ${safety} 自动恢复..."
      SAFETY="$safety"
      set_phase rollback
      if ! rollback_apply "$safety"; then
        yn_err "自动恢复失败，安全备份与恢复材料均保留，请人工处理"
        return 1
      fi
      yn_journal "recover-incomplete op=$op phase=$phase result=rolled-back safety=$safety"
      yn_state_clear
      yn_say "已恢复到上次操作前的数据并确认服务正常。"
      return 0
      ;;
    done | rolled_back)
      yn_state_clear
      return 0
      ;;
    *)
      yn_err "无法识别上次操作阶段：${phase:-空}；请人工检查 $(yn_state_file)"
      return 1
      ;;
  esac
}

# ---------------------------------------------------------------------------
# 预检
# ---------------------------------------------------------------------------

precheck() {
  set_phase precheck
  test_pause

  [ -d "$DATA_DIR" ] || rollback_and_exit "数据目录不存在：$DATA_DIR"
  [ -f "$ARCHIVE" ] || rollback_and_exit "备份不存在：$ARCHIVE"

  if [ -z "$WORK" ]; then
    WORK="$(mktemp -d "${YN_TMPDIR:-/tmp}/yunote-restore.XXXXXXXX")"
    chmod 700 "$WORK"
  fi

  # 临时目录空间：至少容纳解压后的数据库及校验副本
  local arc_kb base_free
  arc_kb=$((($(stat -c '%s' "$ARCHIVE") + 1023) / 1024))
  base_free="$(df -Pk "$WORK" | awk 'NR==2{print $4}')"
  if [ "$base_free" -lt $((arc_kb * 4 + 32768)) ]; then
    rollback_and_exit "临时目录空间不足（需要约 $((arc_kb * 4 + 32768)) KB，可用 ${base_free} KB）"
  fi

  EXTRACT="$WORK/archive/extract"
  if ! yn_verify_archive "$ARCHIVE" "$WORK/archive" >"$WORK/verify.out" 2>"$WORK/verify.err"; then
    cat "$WORK/verify.err" >&2 || true
    rollback_and_exit "归档校验未通过，已中止（服务未停止，数据未修改）"
  fi
  cat "$WORK/verify.out"
  MF="$EXTRACT/manifest.txt"

  # 磁盘空间：数据分区需容纳目标数据库；备份分区需容纳完整安全备份及其校验副本
  local db_bytes data_kb need_data need_backup free_data free_backup
  db_bytes="$(stat -c '%s' "$EXTRACT/yunote.db")"
  data_kb="$(du -sk "$DATA_DIR" | awk '{print $1}')"
  free_data="$(df -Pk "$DATA_DIR" | awk 'NR==2{print $4}')"
  free_backup="$(df -Pk "$BACKUP_DIR" | awk 'NR==2{print $4}')"
  need_data=$(( (db_bytes + 1023) / 1024 + 16384 ))
  need_backup=$(( data_kb * 2 + 16384 ))
  if [ "$free_data" -lt "$need_data" ]; then
    rollback_and_exit "数据目录所在分区空间不足（需要约 ${need_data} KB，可用 ${free_data} KB），未停止服务"
  fi
  if [ "$free_backup" -lt "$need_backup" ]; then
    rollback_and_exit "备份目录所在分区空间不足（需要约 ${need_backup} KB，可用 ${free_backup} KB），未停止服务"
  fi
}

# ---------------------------------------------------------------------------
# 停服 + 完整安全备份（含 WAL/SHM 与密钥）并验证可恢复
# ---------------------------------------------------------------------------

stop_and_safety() {
  set_phase stop
  if ! yn_stop_service; then
    rollback_and_exit "无法确认 YuNote 容器已完全停止，已中止且未修改任何数据"
  fi
  yn_journal "container stopped"

  set_phase backup
  SAFETY="$BACKUP_DIR/pre-restore-$STAMP.tar.gz"
  local tmp_safety="$BACKUP_DIR/.pre-restore-$STAMP-$$.tar.gz.tmp"
  local base name

  base="$(dirname "$DATA_DIR")"
  name="$(basename "$DATA_DIR")"
  if ! tar -czf "$tmp_safety" -C "$base" --transform "s,^${name},data," "$name" 2>"$WORK/safety.err"; then
    cat "$WORK/safety.err" >&2 || true
    rm -f "$tmp_safety"
    rollback_and_exit "完整备份当前数据目录失败"
  fi
  chmod 600 "$tmp_safety" || {
    rm -f "$tmp_safety"
    rollback_and_exit "无法设置安全备份权限"
  }
  if ! mv -f "$tmp_safety" "$SAFETY"; then
    rm -f "$tmp_safety"
    rollback_and_exit "无法写入安全备份 $SAFETY"
  fi

  # 验证安全备份确实可恢复：安全解压、密钥格式、SQLite 完整性
  if ! yn_extract_safety "$SAFETY" "$WORK/safety-check"; then
    rm -f "$SAFETY"
    rollback_and_exit "安全备份解压校验失败"
  fi
  if [ ! -s "$WORK/safety-check/data/yunote.db" ] || [ ! -s "$WORK/safety-check/data/session.key" ]; then
    rm -f "$SAFETY"
    rollback_and_exit "安全备份内容不完整（缺少数据库或密钥）"
  fi
  if ! tr -d '\r\n' <"$WORK/safety-check/data/session.key" | grep -Eq '^[0-9a-f]{64}$'; then
    rm -f "$SAFETY"
    rollback_and_exit "安全备份中的 session.key 格式无效"
  fi
  if ! yn_verify_db "$WORK/safety-check/data/yunote.db" >"$WORK/safety-check.json" 2>"$WORK/safety-check.err"; then
    cat "$WORK/safety-check.err" >&2 || true
    rm -f "$SAFETY"
    rollback_and_exit "安全备份数据库校验失败"
  fi
  yn_journal "safety-backup-ok file=$SAFETY"
}

# ---------------------------------------------------------------------------
# 替换、启动、校验
# ---------------------------------------------------------------------------

apply_restore() {
  set_phase replace
  DATA_REPLACED=1
  if ! replace_data "$EXTRACT"; then
    rollback_and_exit "替换数据文件失败"
  fi
  yn_journal "data-replaced"

  # 测试注入：在数据已替换、尚未启动时模拟强制中断（等同断电）
  if [ "${YN_TEST_CRASH_AT:-}" = "replace" ]; then
    yn_journal "test-crash-at-replace"
    kill -9 $$
  fi

  set_phase start
  test_pause
  if ! start_service_phase; then
    rollback_and_exit "启动容器失败"
  fi
  if ! yn_wait_health; then
    rollback_and_exit "健康检查超时（${YN_HEALTH_TIMEOUT:-60}s）"
  fi
  yn_journal "health-ok"
}

compare_manifest() {
  local json="$1" notes schema sid ssha
  local wnotes wschema wsid wssha
  notes="$(printf '%s' "$json" | sed -n 's/.*"notes": *\([0-9][0-9]*\).*/\1/p' | head -n1)"
  schema="$(printf '%s' "$json" | sed -n 's/.*"schemaVersion": *"\([^"]*\)".*/\1/p' | head -n1)"
  sid="$(printf '%s' "$json" | sed -n 's/.*"sampleNoteId": *\([0-9][0-9]*\).*/\1/p' | head -n1)"
  ssha="$(printf '%s' "$json" | sed -n 's/.*"sampleNoteSha256": *"\([^"]*\)".*/\1/p' | head -n1)"

  wnotes="$(yn_manifest_get "$MF" notes)"
  wschema="$(yn_manifest_get "$MF" schema_version)"
  wsid="$(yn_manifest_get "$MF" sample_note_id)"
  [ -n "$wsid" ] || wsid=0
  wssha="$(yn_manifest_get "$MF" sample_note_sha256)"

  if [ "$notes" != "$wnotes" ]; then
    yn_err "便签数量不一致：清单 ${wnotes}，实际 ${notes:-?}"
    return 1
  fi
  if [ "$schema" != "$wschema" ]; then
    yn_err "schema 版本不一致：清单 ${wschema}，实际 ${schema:-?}"
    return 1
  fi
  if [ "${sid:-0}" != "$wsid" ]; then
    yn_err "样本便签 ID 不一致：清单 ${wsid}，实际 ${sid:-0}"
    return 1
  fi
  if [ "${ssha:-}" != "${wssha:-}" ]; then
    yn_err "样本便签摘要不一致：恢复后的便签内容与备份不符"
    return 1
  fi
  return 0
}

verify_restore() {
  set_phase verify
  local out
  if ! out="$(verify_live)"; then
    rollback_and_exit "恢复后数据库或样本校验失败"
  fi
  if ! compare_manifest "$out"; then
    rollback_and_exit "恢复后便签数量或样本校验不一致"
  fi
  yn_journal "verify-ok notes=$(yn_manifest_get "$MF" notes)"
}

finish_ok() {
  set_phase done
  yn_journal "restore-ok archive=$ARCHIVE safety=$SAFETY"
  yn_state_clear
  trap - ERR INT TERM HUP EXIT
  yn_say "恢复成功：已应用 $(basename "$ARCHIVE")"
  yn_say "  便签数：$(yn_manifest_get "$MF" notes)  备份创建时间：$(yn_manifest_get "$MF" created_at)"
  yn_say "  恢复前安全备份：$SAFETY（请保留）"
  if [ -n "${WORK:-}" ] && [ -d "$WORK" ]; then rm -rf "$WORK" || true; fi
  WORK=""
}

main() {
  local input="${1:-}"
  [ -n "$input" ] || {
    yn_err "用法: restore.sh <备份归档.tar.gz>"
    exit 1
  }
  [ -f "$input" ] || yn_die "备份不存在：$input"
  ARCHIVE="$(cd "$(dirname "$input")" && pwd)/$(basename "$input")"
  STAMP="$(yn_stamp)"
  STARTED_AT="$(yn_now_iso)"
  DATA_DIR="$(yn_host_data)"
  BACKUP_DIR="$(yn_backups_dir)"

  umask 077
  yn_lock exclusive
  trap cleanup_exit EXIT

  # 恢复过程中任何未处理错误、Ctrl-C / kill 都必须走回滚路径
  trap 'on_err $LINENO $?' ERR
  trap 'on_signal INT' INT
  trap 'on_signal TERM' TERM
  trap 'on_signal HUP' HUP

  if ! recover_incomplete; then
    yn_err "存在未完成的维护操作且自动恢复失败，已中止；请按上述提示人工处理"
    exit 1
  fi

  precheck
  stop_and_safety
  apply_restore
  verify_restore
  finish_ok
}

main "$@"
