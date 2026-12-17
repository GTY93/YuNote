#!/usr/bin/env bash
# YuNote 维护脚本自动化测试套件（备份 / 校验 / 恢复 / 回滚 / 故障注入）。
#
# 在隔离的临时部署目录中运行：复制 scripts/ 与 docker-compose.yml，使用独立端口，
# 只操作本机测试容器 yunote，不会触碰任何正式部署或真实数据。
#
# 用法：YN_IMAGE=yunote:test bash tests/maintenance/run.sh
# 需要：root（或可 sudo）、docker + compose、curl、python3、setpriv。
set -uo pipefail
# 使用临时部署的 .env，避免继承外层 CI 的端口和挂载路径。
unset YN_PORT YN_HOST_DATA

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
IMAGE="${YN_IMAGE:-yunote:test}"
PORT="${YN_TEST_PORT:-18098}"
BASE="http://127.0.0.1:${PORT}"
CLIENT="$HERE/note_client.py"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/yunote-maint-test.XXXXXXXX")"
chmod 700 "$WORK"
DEPLOY="$WORK/deploy"

export YN_HEALTH_TIMEOUT="${YN_HEALTH_TIMEOUT:-45}"

TOTAL=0
PASSED=0
FAILED=0
FAILED_CASES=()

fail() {
  echo "断言失败: $*" >&2
  return 1
}

assert_eq() {
  if [ "$1" != "$2" ]; then
    echo "断言失败: $3（期望 [$2]，实际 [$1]）" >&2
    return 1
  fi
}

client() { python3 "$CLIENT" "$@"; }

deploy_script() {
  local script="$1"
  shift
  ( cd "$DEPLOY" && bash "scripts/$script" "$@" )
}

init_stack() {
  ( cd "$DEPLOY" && bash scripts/init.sh --local )
}

compose_down() {
  ( cd "$DEPLOY" && docker compose down ) >/dev/null 2>&1 || true
  docker rm -f yunote >/dev/null 2>&1 || true
}

container_started_at() {
  docker inspect -f '{{.State.StartedAt}}' yunote 2>/dev/null || echo missing
}

archive_of() { cat "$WORK/$1.path"; }

setup_deploy() {
  mkdir -p "$DEPLOY"
  cp -r "$REPO/scripts" "$DEPLOY/scripts"
  cp "$REPO/docker-compose.yml" "$REPO/.env.example" "$DEPLOY/"
  cat >"$DEPLOY/.env" <<EOF
YN_IMAGE=$IMAGE
YN_PORT=$PORT
YN_HOST_DATA=./data
YN_PUBLIC_ORIGIN=$BASE
YN_COOKIE_SECURE=false
YN_RATE_CREATE_PER_MIN=600
YN_RATE_WRITE_PER_MIN=9000
YN_RATE_UNLOCK_PER_15MIN=200
YN_RATE_UNLOCK_IP_PER_15MIN=600
YN_RATE_RECOVER_PER_15MIN=100
EOF
  chmod 600 "$DEPLOY/.env"
}

cleanup() {
  local rc=$?
  trap - EXIT
  ( cd "$DEPLOY" 2>/dev/null && docker compose down ) >/dev/null 2>&1 || true
  docker rm -f yunote >/dev/null 2>&1 || true
  if [ "${YN_KEEP_WORK:-0}" = "1" ]; then
    echo "保留测试目录：$WORK"
  else
    rm -rf "$WORK" || true
  fi
  exit "$rc"
}

run_case() {
  local name="$1"
  shift
  TOTAL=$((TOTAL + 1))
  printf '\n=== [%02d] %s ===\n' "$TOTAL" "$name"
  # 注意：不能用 if ( ... ) 包裹，bash 会在条件上下文中关闭子 shell 的 errexit，
  # 导致断言失败被吞掉。这里让子 shell 作为独立命令执行并显式读取退出码。
  local rc=0
  ( set -Eeuo pipefail; "$@" )
  rc=$?
  if [ "$rc" -eq 0 ]; then
    PASSED=$((PASSED + 1))
    printf 'PASS  %s\n' "$name"
  else
    FAILED=$((FAILED + 1))
    FAILED_CASES+=("$name")
    printf 'FAIL  %s\n' "$name"
  fi
}

# ---------------------------------------------------------------------------
# 场景实现
# ---------------------------------------------------------------------------

case_fresh_install() {
  compose_down
  rm -rf "$DEPLOY/data" "$DEPLOY/backups"
  init_stack
  curl -fsS "$BASE/api/health" | grep -q '"status":"ok"' || fail "健康检查未返回 status=ok"
  assert_eq "$(docker exec yunote id -u)" "1000" "容器进程 UID 应为 1000"
  assert_eq "$(docker exec yunote id -g)" "1000" "容器进程 GID 应为 1000"
  assert_eq "$(stat -c '%u:%g' "$DEPLOY/data")" "1000:1000" "数据目录所有者"
  assert_eq "$(stat -c '%a' "$DEPLOY/data")" "700" "数据目录权限"
  assert_eq "$(stat -c '%u:%g' "$DEPLOY/data/session.key")" "1000:1000" "session.key 所有者"
  assert_eq "$(stat -c '%a' "$DEPLOY/data/session.key")" "600" "session.key 权限"
  assert_eq "$(stat -c '%u:%g' "$DEPLOY/backups")" "1000:1000" "备份目录所有者"
  assert_eq "$(stat -c '%a' "$DEPLOY/backups")" "700" "备份目录权限"
  [ -s "$DEPLOY/data/yunote.db" ] || fail "数据库文件未创建"
  [ -s "$DEPLOY/data/session.key" ] || fail "session.key 未创建"
  tr -d '\r\n' <"$DEPLOY/data/session.key" | grep -Eq '^[0-9a-f]{64}$' || fail "session.key 格式无效"
  assert_eq "$(docker inspect -f '{{.State.Running}}' yunote)" "true" "容器未运行"
}

case_permission_failure() {
  local dir out rc=0 before after
  dir="$(mktemp -d /tmp/yunote-permtest.XXXXXXXX)"
  chmod 755 "$dir"
  cp -r "$REPO/scripts" "$dir/scripts"
  cp "$REPO/docker-compose.yml" "$REPO/.env.example" "$dir/"
  cat >"$dir/.env" <<EOF
YN_IMAGE=$IMAGE
YN_PORT=$((PORT + 1))
YN_HOST_DATA=./data
YN_PUBLIC_ORIGIN=http://127.0.0.1:$((PORT + 1))
YN_COOKIE_SECURE=false
EOF
  chmod 644 "$dir/.env"
  mkdir -p "$dir/data" "$dir/backups"
  chown -R 65534:65534 "$dir/data" "$dir/backups"
  chmod 700 "$dir/data" "$dir/backups"

  before="$(docker ps -a --format '{{.ID}} {{.Names}}' | sort)"
  out="$(cd "$dir" && setpriv --reuid=65534 --regid=65534 --clear-groups bash scripts/init.sh --local 2>&1)" || rc=$?
  printf '%s\n' "$out"
  rm -rf "$dir"
  [ "$rc" -ne 0 ] || fail "目录所有权无法修正时 init.sh 应失败退出"
  printf '%s' "$out" | grep -q '1000:1000' || fail "错误信息应明确说明 1000:1000 所有权要求"
  printf '%s' "$out" | grep -q '错误' || fail "应输出明确错误"
  printf '%s' "$out" | grep -q '已启动' && fail "失败时不应启动容器"
  after="$(docker ps -a --format '{{.ID}} {{.Names}}' | sort)"
  assert_eq "$after" "$before" "权限失败时不应创建或改动容器"
}

case_empty_backup() {
  local out path files vout
  out="$(deploy_script backup.sh)"
  printf '%s\n' "$out"
  path="$(printf '%s\n' "$out" | sed -n 's/^备份完成：//p' | head -n1)"
  [ -n "$path" ] && [ -f "$path" ] || fail "空库备份未生成"
  assert_eq "$(stat -c '%a' "$path")" "600" "归档权限应为 600"
  files="$(tar -tzf "$path" | sort | tr '\n' ' ')"
  assert_eq "$files" "manifest.txt report.json session.key yunote.db " "归档必须且只能包含四个文件"
  vout="$(deploy_script verify-backup.sh "$path")"
  printf '%s\n' "$vout"
  printf '%s' "$vout" | grep -q 'notes=0' || fail "空库备份应记录 notes=0"
  printf '%s' "$vout" | grep -q '校验通过' || fail "空库备份校验应通过"
}

case_persistence() {
  local slug locked key_before
  slug="$(client create "$BASE" "alpha v1" "$WORK/owner.cookies")"
  printf '%s' "$slug" >"$WORK/slug"
  locked="$(client create "$BASE" "secret v1" "$WORK/locked.cookies" --lock view --password "testpass1234")"
  printf '%s' "$locked" >"$WORK/locked.slug"
  client check "$BASE" "$slug" "$WORK/owner.cookies" "alpha v1"
  client check "$BASE" "$locked" "$WORK/locked.cookies" "secret v1"

  key_before="$(sha256sum "$DEPLOY/data/session.key" | awk '{print $1}')"
  printf '%s' "$key_before" >"$WORK/key.sha"

  docker rm -f yunote >/dev/null
  init_stack
  assert_eq "$(sha256sum "$DEPLOY/data/session.key" | awk '{print $1}')" "$key_before" "重建容器后 session.key 应保持不变"
  assert_eq "$(docker exec yunote id -u)" "1000" "重建后容器 UID"
  client check "$BASE" "$slug" "$WORK/owner.cookies" "alpha v1"
  client check "$BASE" "$locked" "$WORK/locked.cookies" "secret v1"
  client unlock "$BASE" "$locked" "$WORK/guest.cookies" "testpass1234" "secret v1"
  docker exec yunote /app/yunote -verify-backup /app/data/yunote.db | grep -q '"ok": true' || fail "重建后数据库校验失败"
}

case_backup_a() {
  local out path files mf vout key
  sleep 1
  out="$(deploy_script backup.sh)"
  printf '%s\n' "$out"
  path="$(printf '%s\n' "$out" | sed -n 's/^备份完成：//p' | head -n1)"
  [ -n "$path" ] && [ -f "$path" ] || fail "备份未生成"
  printf '%s' "$path" >"$WORK/archiveA.path"
  assert_eq "$(stat -c '%a' "$path")" "600" "归档权限应为 600"
  assert_eq "$(stat -c '%a' "$DEPLOY/backups")" "700" "备份目录权限应为 700"
  files="$(tar -tzf "$path" | sort | tr '\n' ' ')"
  assert_eq "$files" "manifest.txt report.json session.key yunote.db " "归档必须且只能包含四个文件"
  mkdir -p "$WORK/checkA"
  tar -xzf "$path" -C "$WORK/checkA"
  mf="$WORK/checkA/manifest.txt"
  for k in version backup_format_version created_at schema_version notes db_sha256 session_key_sha256 report_sha256; do
    grep -q "^${k}=." "$mf" || fail "清单缺少字段或为空：$k"
  done
  assert_eq "$(sed -n 's/^backup_format_version=//p' "$mf")" "2" "备份格式版本"
  assert_eq "$(sed -n 's/^notes=//p' "$mf")" "2" "便签数量"
  grep -q '^sample_note_sha256=[0-9a-f]\{64\}$' "$mf" || fail "样本便签摘要缺失"
  vout="$(deploy_script verify-backup.sh "$path")"
  printf '%s\n' "$vout"
  printf '%s' "$vout" | grep -q '校验通过' || fail "verify-backup.sh 应通过"
  key="$(tr -d '\r\n' <"$DEPLOY/data/session.key")"
  case "$out$vout" in
    *"$key"*) fail "输出中不得包含会话密钥正文" ;;
  esac
}

case_backup_b() {
  local slug out path
  slug="$(cat "$WORK/slug")"
  client update "$BASE" "$slug" "$WORK/owner.cookies" "alpha v2"
  client check "$BASE" "$slug" "$WORK/owner.cookies" "alpha v2"
  sleep 1
  out="$(deploy_script backup.sh)"
  printf '%s\n' "$out"
  path="$(printf '%s\n' "$out" | sed -n 's/^备份完成：//p' | head -n1)"
  [ -n "$path" ] && [ -f "$path" ] || fail "第二份备份未生成"
  printf '%s' "$path" >"$WORK/archiveB.path"
  assert_eq "$(tar -xzf "$path" -O manifest.txt | sed -n 's/^notes=//p')" "2" "第二份备份便签数"
}

case_missing_key() {
  local before after out rc=0 started
  before="$(ls "$DEPLOY/backups"/yunote-*.tar.gz 2>/dev/null | wc -l)"
  started="$(container_started_at)"
  mv "$DEPLOY/data/session.key" "$WORK/session.key.saved"
  out="$(deploy_script backup.sh 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "缺少 session.key 时备份必须失败"
  printf '%s' "$out" | grep -q 'session.key' || fail "错误信息应说明缺少 session.key"
  after="$(ls "$DEPLOY/backups"/yunote-*.tar.gz 2>/dev/null | wc -l)"
  assert_eq "$after" "$before" "失败时不得新增归档"
  if ls "$DEPLOY/backups"/.incomplete-* >/dev/null 2>&1; then fail "失败时不得残留不完整产物"; fi
  mv "$WORK/session.key.saved" "$DEPLOY/data/session.key"
  chown 1000:1000 "$DEPLOY/data/session.key"
  chmod 600 "$DEPLOY/data/session.key"
  assert_eq "$(container_started_at)" "$started" "备份失败不应影响运行中的服务"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
}

case_legacy_backup_rejected() {
  local out rc=0 started before
  mkdir -p "$WORK/legacy"
  tar -xzf "$(archive_of archiveA)" -C "$WORK/legacy"
  rm -f "$WORK/legacy/session.key"
  ( cd "$WORK/legacy" && tar -czf "$WORK/legacy.tar.gz" yunote.db manifest.txt report.json )
  rc=0
  out="$(deploy_script verify-backup.sh "$WORK/legacy.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "缺少密钥的旧备份必须拒绝校验"
  printf '%s' "$out" | grep -q 'session.key' || fail "应明确说明缺少 session.key"

  started="$(container_started_at)"
  before="$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')"
  rc=0
  out="$(deploy_script restore.sh "$WORK/legacy.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "缺少密钥的旧备份必须拒绝恢复"
  printf '%s' "$out" | grep -q 'session.key' || fail "恢复拒绝信息应说明 session.key"
  assert_eq "$(container_started_at)" "$started" "拒绝旧备份时不得重启或停服"
  assert_eq "$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')" "$before" "拒绝旧备份时不得修改原数据"
}

case_corrupt_key() {
  local out rc=0 saved started before newsha
  saved="$(cat "$DEPLOY/data/session.key")"

  # (a) 运行中的实例密钥损坏：拒绝备份
  printf 'deadbeef\n' >"$DEPLOY/data/session.key"
  chown 1000:1000 "$DEPLOY/data/session.key"
  chmod 600 "$DEPLOY/data/session.key"
  rc=0
  out="$(deploy_script backup.sh 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "密钥损坏时备份必须失败"
  printf '%s' "$out" | grep -q 'session.key' || fail "应说明 session.key 格式无效"
  printf '%s\n' "$saved" >"$DEPLOY/data/session.key"
  chown 1000:1000 "$DEPLOY/data/session.key"
  chmod 600 "$DEPLOY/data/session.key"

  # (b) 归档内密钥被篡改（即使清单哈希同步更新，格式校验也必须失败）
  mkdir -p "$WORK/badkey"
  tar -xzf "$(archive_of archiveA)" -C "$WORK/badkey"
  printf 'corrupted-key-material\n' >"$WORK/badkey/session.key"
  newsha="$(sha256sum "$WORK/badkey/session.key" | awk '{print $1}')"
  sed -i "s/^session_key_sha256=.*/session_key_sha256=$newsha/" "$WORK/badkey/manifest.txt"
  ( cd "$WORK/badkey" && tar -czf "$WORK/badkey.tar.gz" yunote.db session.key manifest.txt report.json )

  rc=0
  out="$(deploy_script verify-backup.sh "$WORK/badkey.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "密钥损坏的归档必须校验失败"
  printf '%s' "$out" | grep -q 'session.key' || fail "应说明 session.key 格式无效"

  started="$(container_started_at)"
  before="$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')"
  rc=0
  out="$(deploy_script restore.sh "$WORK/badkey.tar.gz" 2>&1)" || rc=$?
  [ "$rc" -ne 0 ] || fail "密钥损坏的归档必须拒绝恢复"
  assert_eq "$(container_started_at)" "$started" "拒绝恢复时不得重启或停服"
  assert_eq "$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')" "$before" "拒绝恢复时不得修改原数据"
}

case_corrupt_db() {
  local out rc=0 started before newsha
  mkdir -p "$WORK/baddb"
  tar -xzf "$(archive_of archiveA)" -C "$WORK/baddb"
  printf 'this is not a sqlite database file\n' >"$WORK/baddb/yunote.db"
  newsha="$(sha256sum "$WORK/baddb/yunote.db" | awk '{print $1}')"
  sed -i "s/^db_sha256=.*/db_sha256=$newsha/" "$WORK/baddb/manifest.txt"
  ( cd "$WORK/baddb" && tar -czf "$WORK/baddb.tar.gz" yunote.db session.key manifest.txt report.json )

  rc=0
  out="$(deploy_script verify-backup.sh "$WORK/baddb.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "数据库损坏的归档必须校验失败"

  started="$(container_started_at)"
  before="$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')"
  rc=0
  out="$(deploy_script restore.sh "$WORK/baddb.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "数据库损坏时必须拒绝恢复"
  assert_eq "$(container_started_at)" "$started" "拒绝恢复不得停服或重启"
  assert_eq "$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')" "$before" "拒绝恢复不得修改原数据"
  [ ! -f "$DEPLOY/backups/.maintenance/active" ] || fail "预检失败不应留下未完成阶段记录"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
}

case_sha_mismatch() {
  local out rc=0 started before
  mkdir -p "$WORK/badsha"
  tar -xzf "$(archive_of archiveA)" -C "$WORK/badsha"
  sed -i 's/^db_sha256=.*/db_sha256=0000000000000000000000000000000000000000000000000000000000000000/' "$WORK/badsha/manifest.txt"
  ( cd "$WORK/badsha" && tar -czf "$WORK/badsha.tar.gz" yunote.db session.key manifest.txt report.json )

  rc=0
  out="$(deploy_script verify-backup.sh "$WORK/badsha.tar.gz" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "SHA256 不匹配必须校验失败"
  printf '%s' "$out" | grep -q 'SHA256' || fail "应说明 SHA256 不匹配"

  started="$(container_started_at)"
  before="$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')"
  rc=0
  out="$(deploy_script restore.sh "$WORK/badsha.tar.gz" 2>&1)" || rc=$?
  [ "$rc" -ne 0 ] || fail "SHA256 不匹配必须拒绝恢复"
  assert_eq "$(container_started_at)" "$started" "拒绝恢复不得停服或重启"
  assert_eq "$(sha256sum "$DEPLOY/data/yunote.db" | awk '{print $1}')" "$before" "拒绝恢复不得修改原数据"
}

case_interrupted_restore() {
  local rc=0 out
  rc=0
  out="$(cd "$DEPLOY" && YN_TEST_CRASH_AT=replace bash scripts/restore.sh "$(archive_of archiveA)" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "中断注入应导致恢复命令非零退出"
  [ -f "$DEPLOY/backups/.maintenance/active" ] || fail "应留下持久化阶段记录"
  grep -q '^phase=replace' "$DEPLOY/backups/.maintenance/active" || fail "阶段记录应为 replace"
  [ -f "$DEPLOY/backups/maintenance.log" ] || fail "应写入维护日志"
  grep -q 'test-crash-at-replace' "$DEPLOY/backups/maintenance.log" || fail "日志应记录中断阶段"

  rc=0
  out="$(deploy_script restore.sh "$(archive_of archiveA)" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -eq 0 ] || fail "中断后再次执行恢复应能自动恢复并成功"
  printf '%s' "$out" | grep -q '检测到上次未完成的维护操作' || fail "应识别未完成操作"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v1"
  client unlock "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/guest2.cookies" "testpass1234" "secret v1"
  [ ! -f "$DEPLOY/backups/.maintenance/active" ] || fail "成功后应清除阶段记录"
  ls "$DEPLOY/backups"/pre-restore-*.tar.gz >/dev/null 2>&1 || fail "应保留安全备份"

  # 回到 v2 基线
  rc=0
  out="$(deploy_script restore.sh "$(archive_of archiveB)" 2>&1)" || rc=$?
  [ "$rc" -eq 0 ] || { printf '%s\n' "$out"; fail "恢复 B 失败"; }
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
}

case_start_failure_rollback() {
  local rc=0 out rec
  rc=0
  out="$(cd "$DEPLOY" && YN_TEST_FAIL_START=1 bash scripts/restore.sh "$(archive_of archiveA)" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "启动失败时恢复命令必须返回非零"
  printf '%s' "$out" | grep -q '回滚' || fail "应执行并报告自动回滚"
  assert_eq "$(docker inspect -f '{{.State.Running}}' yunote)" "true" "回滚后容器应运行"
  curl -fsS "$BASE/api/health" | grep -q '"status":"ok"' || fail "回滚后健康检查应通过"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
  client unlock "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/guest3.cookies" "testpass1234" "secret v1"
  rec="$(ls -t "$DEPLOY/backups"/failed-restore-*.log 2>/dev/null | head -n1)"
  [ -n "$rec" ] && [ -f "$rec" ] || fail "应写入失败记录"
  grep -q '^failed_phase=start$' "$rec" || fail "失败记录应注明 start 阶段"
  grep -q '^rollback=success$' "$rec" || fail "失败记录应注明回滚成功"
  ls "$DEPLOY/backups"/pre-restore-*.tar.gz >/dev/null 2>&1 || fail "应保留安全备份"
  [ ! -f "$DEPLOY/backups/.maintenance/active" ] || fail "回滚成功后应清除阶段记录"
}

case_verify_failure_rollback() {
  local rc=0 out
  rc=0
  out="$(cd "$DEPLOY" && YN_TEST_FAIL_VERIFY=1 bash scripts/restore.sh "$(archive_of archiveA)" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -ne 0 ] || fail "样本校验失败时恢复命令必须返回非零"
  printf '%s' "$out" | grep -q '回滚' || fail "应执行并报告自动回滚"
  tail -n 20 "$DEPLOY/backups/maintenance.log" | grep -q 'rollback stop-confirmed' || fail "回滚前必须先停服并确认停止"
  assert_eq "$(docker inspect -f '{{.State.Running}}' yunote)" "true" "回滚后容器应运行"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
}

case_signal_rollback() {
  local pid rc=0 i
  cd "$DEPLOY"
  YN_TEST_PAUSE_AT=start YN_TEST_PAUSE_SECONDS=4 bash scripts/restore.sh "$(archive_of archiveA)" >"$WORK/sig.out" 2>&1 &
  pid=$!
  for i in $(seq 1 20); do
    if [ -f "$DEPLOY/backups/.maintenance/active" ] && grep -q '^phase=start' "$DEPLOY/backups/.maintenance/active"; then break; fi
    sleep 0.5
  done
  grep -q '^phase=start' "$DEPLOY/backups/.maintenance/active" || fail "未进入 start 阶段"
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" || rc=$?
  cat "$WORK/sig.out"
  [ "$rc" -ne 0 ] || fail "收到中断信号后恢复命令必须返回非零"
  grep -q '收到中断信号' "$WORK/sig.out" || fail "应记录中断信号并执行回滚"
  assert_eq "$(docker inspect -f '{{.State.Running}}' yunote)" "true" "信号回滚后容器应运行"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
  [ ! -f "$DEPLOY/backups/.maintenance/active" ] || fail "信号回滚成功后应清除阶段记录"
}

case_rollback_result() {
  curl -fsS "$BASE/api/health" | grep -q '"status":"ok"' || fail "回滚后健康检查失败"
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
  client check "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/locked.cookies" "secret v1"
  client unlock "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/guest4.cookies" "testpass1234" "secret v1"
  docker exec yunote /app/yunote -verify-backup /app/data/yunote.db | grep -q '"notes": 2' || fail "回滚后便签数量应为 2"
  ls "$DEPLOY/backups"/pre-restore-*.tar.gz >/dev/null 2>&1 || fail "安全备份应保留"
}

case_concurrent_restore() {
  local pid rc1=0 rc2=0 out2
  ( cd "$DEPLOY" && YN_TEST_PAUSE_AT=precheck YN_TEST_PAUSE_SECONDS=6 bash scripts/restore.sh "$(archive_of archiveA)" >"$WORK/conc1.out" 2>&1 ) &
  pid=$!
  sleep 1.5
  out2="$(deploy_script restore.sh "$(archive_of archiveA)" 2>&1)" || rc2=$?
  printf '%s\n' "$out2"
  [ "$rc2" -ne 0 ] || fail "并发执行恢复脚本必须被拒绝"
  printf '%s' "$out2" | grep -q '正在进行' || fail "拒绝信息应说明已有维护操作在运行"
  rc1=0
  wait "$pid" || rc1=$?
  [ "$rc1" -eq 0 ] || { cat "$WORK/conc1.out"; fail "先启动的恢复应成功完成"; }
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v1"

  local rc=0 out
  rc=0
  out="$(deploy_script restore.sh "$(archive_of archiveB)" 2>&1)" || rc=$?
  [ "$rc" -eq 0 ] || { printf '%s\n' "$out"; fail "恢复 B 失败"; }
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v2"
}

case_normal_restore() {
  local rc=0 out notes
  rc=0
  out="$(deploy_script restore.sh "$(archive_of archiveA)" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  [ "$rc" -eq 0 ] || fail "正常恢复应成功"
  printf '%s' "$out" | grep -q '恢复成功' || fail "应输出恢复成功"
  assert_eq "$(docker inspect -f '{{.State.Running}}' yunote)" "true" "恢复后容器应运行"
  curl -fsS "$BASE/api/health" | grep -q '"status":"ok"' || fail "恢复后健康检查应通过"
  # 原有管理凭据仍然有效
  client check "$BASE" "$(cat "$WORK/slug")" "$WORK/owner.cookies" "alpha v1"
  client check "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/locked.cookies" "secret v1"
  client unlock "$BASE" "$(cat "$WORK/locked.slug")" "$WORK/guest5.cookies" "testpass1234" "secret v1"
  notes="$(tar -xzf "$(archive_of archiveA)" -O manifest.txt | sed -n 's/^notes=//p')"
  assert_eq "$notes" "2" "恢复的归档便签数"
  [ ! -f "$DEPLOY/backups/.maintenance/active" ] || fail "恢复成功后应清除阶段记录"
  assert_eq "$(stat -c '%u:%g' "$DEPLOY/data")" "1000:1000" "恢复后数据目录所有者"
  assert_eq "$(stat -c '%a' "$DEPLOY/data/session.key")" "600" "恢复后 session.key 权限"
  assert_eq "$(tr -d '\r\n' <"$DEPLOY/data/session.key" | sha256sum | awk '{print $1}')" "$(tar -xzf "$(archive_of archiveA)" -O session.key | tr -d '\r\n' | sha256sum | awk '{print $1}')" "恢复后的 session.key 应与归档一致"
}

# ---------------------------------------------------------------------------
# 主流程
# ---------------------------------------------------------------------------

echo "YuNote 维护脚本测试"
echo "  镜像：$IMAGE  端口：$PORT  临时目录：$WORK"
docker image inspect "$IMAGE" >/dev/null 2>&1 || {
  echo "镜像 $IMAGE 不存在，请先构建：docker build -t $IMAGE ." >&2
  exit 1
}
setup_deploy
trap cleanup EXIT
compose_down

run_case "全新 Docker 安装：非 root 启动、权限正确、健康检查通过" case_fresh_install
run_case "目录权限无法修正：明确报错并停止执行" case_permission_failure
run_case "空库备份：四个文件齐全、notes=0、校验通过" case_empty_backup
run_case "容器删除重建：便签、密钥与管理身份保持有效" case_persistence
run_case "正常备份：四个文件齐全、清单字段完整、归档校验通过" case_backup_a
run_case "更新正文并生成第二份备份" case_backup_b
run_case "缺少 session.key：拒绝备份且无残缺成品" case_missing_key
run_case "缺少密钥的旧备份：禁止校验与常规恢复" case_legacy_backup_rejected
run_case "密钥损坏：备份与归档校验均失败" case_corrupt_key
run_case "数据库损坏：拒绝恢复且不影响原数据" case_corrupt_db
run_case "任一 SHA256 不匹配：拒绝恢复" case_sha_mismatch
run_case "恢复过程中断：识别阶段并安全恢复" case_interrupted_restore
run_case "恢复后启动失败：自动回滚并验证原服务" case_start_failure_rollback
run_case "恢复后样本校验失败：先确认停服再回滚" case_verify_failure_rollback
run_case "收到 SIGTERM 中断：自动回滚并保持原服务" case_signal_rollback
run_case "自动回滚完成：原数据可访问、原凭据有效" case_rollback_result
run_case "并发运行恢复脚本：拒绝重复执行" case_concurrent_restore
run_case "正常恢复完成：原有管理凭据有效" case_normal_restore

echo
echo "==================== 结果 ===================="
echo "通过：$PASSED / $TOTAL"
if [ "$FAILED" -ne 0 ]; then
  echo "失败：$FAILED"
  for c in "${FAILED_CASES[@]}"; do echo "  - $c"; done
  exit 1
fi
echo "全部通过"
