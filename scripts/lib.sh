#!/usr/bin/env bash
# YuNote 维护脚本公共函数库（仅被 source，不直接执行）。
#
# 约定：
#   - 所有脚本在项目根目录执行，数据目录由 YN_HOST_DATA / .env 决定（默认 ./data）。
#   - 备份目录固定为 <项目根>/backups（可用 YN_BACKUP_DIR 覆盖）。
#   - 任何失败都必须返回非零状态并向 stderr 输出原因，禁止静默忽略。

YN_ROOT="${YN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
YN_BACKUP_FORMAT_VERSION=2
YN_REQUIRED_FILES=(yunote.db session.key manifest.txt report.json)
YN_REQUIRED_MANIFEST_KEYS=(version backup_format_version created_at schema_version notes db_sha256 session_key_sha256 report_sha256)

# ---------------------------------------------------------------------------
# 输出与基础工具
# ---------------------------------------------------------------------------

yn_say() { printf '%s\n' "$*"; }
yn_err() { printf '错误：%s\n' "$*" >&2; }
yn_die() {
  yn_err "$*"
  exit 1
}

yn_now_iso() { date -u +%Y-%m-%dT%H:%M:%SZ; }
yn_stamp() { date +%Y%m%d-%H%M%S; }

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

# yn_env KEY DEFAULT — 优先取进程环境变量，其次 .env，最后默认值。
yn_env() {
  local key="$1" def="${2:-}" val=""
  if [ -n "${!key:-}" ]; then
    printf '%s' "${!key}"
    return 0
  fi
  if [ -f "$YN_ROOT/.env" ]; then
    val="$(sed -n "s/^${key}=//p" "$YN_ROOT/.env" | tail -n1 | tr -d '\r' | sed 's/[[:space:]]*$//')"
  fi
  if [ -n "$val" ]; then
    printf '%s' "$val"
  else
    printf '%s' "$def"
  fi
}

yn_port() { yn_env YN_PORT 8098; }

# 宿主机上的数据目录绝对路径（与 compose 中 ${YN_HOST_DATA:-./data} 保持一致）。
yn_host_data() {
  local d
  d="$(yn_env YN_HOST_DATA ./data)"
  case "$d" in
    /*) printf '%s' "$d" ;;
    *) d="${d#./}"; printf '%s/%s' "$YN_ROOT" "$d" ;;
  esac
}

yn_backups_dir() {
  local d
  d="$(yn_env YN_BACKUP_DIR "$YN_ROOT/backups")"
  case "$d" in
    /*) printf '%s' "$d" ;;
    *) printf '%s/%s' "$YN_ROOT" "${d#./}" ;;
  esac
}

# ---------------------------------------------------------------------------
# Docker Compose 封装
# ---------------------------------------------------------------------------

yn_compose() { ( cd "$YN_ROOT" && docker compose "$@" ); }

yn_image() {
  local img=""
  img="$(cd "$YN_ROOT" && docker compose config --images 2>/dev/null | head -n1 || true)"
  if [ -z "$img" ]; then img="$(yn_env YN_IMAGE yunote:local)"; fi
  printf '%s' "$img"
}

yn_running() {
  local id
  id="$(yn_compose ps --status running -q yunote 2>/dev/null || true)"
  [ -n "$id" ]
}

# 停止容器并确认其已完全退出；失败返回非零，调用方不得继续替换数据。
yn_stop_service() {
  yn_compose stop -t 30 yunote >/dev/null 2>&1 || true
  local i
  for i in $(seq 1 30); do
    if ! yn_running; then return 0; fi
    sleep 1
  done
  return 1
}

yn_start_service() {
  yn_compose up -d --no-build yunote >/dev/null 2>&1
}

yn_health() {
  curl -fsS --max-time 3 "http://127.0.0.1:$(yn_port)/api/health" >/dev/null 2>&1
}

yn_wait_health() {
  local timeout="${YN_HEALTH_TIMEOUT:-60}" i
  for i in $(seq 1 "$timeout"); do
    if yn_health; then return 0; fi
    sleep 1
  done
  return 1
}

# ---------------------------------------------------------------------------
# 锁、持久化阶段记录与日志
# ---------------------------------------------------------------------------

yn_maint_dir() { printf '%s/.maintenance' "$(yn_backups_dir)"; }

yn_ensure_dirs() {
  local b m
  b="$(yn_backups_dir)"
  m="$(yn_maint_dir)"
  mkdir -p "$b" "$m" || return 1
  chmod 700 "$b" "$m" || return 1
  return 0
}

# yn_lock [exclusive|shared] — 非阻塞互斥锁；并发执行时立即失败退出。
yn_lock() {
  local mode="${1:-exclusive}" flag="-x"
  if [ "$mode" = "shared" ]; then flag="-s"; fi
  yn_ensure_dirs || yn_die "无法准备备份目录 $(yn_backups_dir)"
  exec 9>"$(yn_maint_dir)/lock" || yn_die "无法打开维护锁文件"
  chmod 600 "$(yn_maint_dir)/lock" 2>/dev/null || true
  if ! flock -n "$flag" 9; then
    yn_die "另一个维护操作正在进行中，拒绝并发执行（锁文件：$(yn_maint_dir)/lock）"
  fi
  export YN_LOCK_HELD=1
}

yn_state_file() { printf '%s/active' "$(yn_maint_dir)"; }

yn_state_exists() { [ -f "$(yn_state_file)" ]; }

yn_state_write() {
  local f tmp kv
  f="$(yn_state_file)"
  tmp="$f.tmp.$$"
  ( umask 077; : > "$tmp" ) || return 1
  chmod 600 "$tmp" 2>/dev/null || true
  for kv in "$@"; do
    printf '%s\n' "$kv" >> "$tmp" || return 1
  done
  mv -f "$tmp" "$f"
}

yn_state_read() {
  local f
  f="$(yn_state_file)"
  [ -f "$f" ] || return 1
  sed -n "s/^$1=//p" "$f" | head -n1
}

yn_state_clear() { rm -f "$(yn_state_file)"; }

yn_journal() {
  local f
  f="$(yn_backups_dir)/maintenance.log"
  ( umask 077; printf '%s %s\n' "$(yn_now_iso)" "$*" >> "$f" ) 2>/dev/null || true
  chmod 600 "$f" 2>/dev/null || true
}

# ---------------------------------------------------------------------------
# JSON / 清单解析（report.json 为固定格式，逐字段提取即可）
# ---------------------------------------------------------------------------

yn_json_str() { sed -n 's/.*"'"$2"'": *"\([^"]*\)".*/\1/p' "$1" | head -n1; }
yn_json_num() { sed -n 's/.*"'"$2"'": *\([0-9][0-9]*\).*/\1/p' "$1" | head -n1; }
yn_json_bool() { sed -n 's/.*"'"$2"'": *\(true\|false\).*/\1/p' "$1" | head -n1; }

yn_manifest_get() { sed -n "s/^$2=//p" "$1" | head -n1; }

# ---------------------------------------------------------------------------
# 数据库校验（优先使用本地二进制，否则用镜像内的一次性 CLI）
# ---------------------------------------------------------------------------

# yn_verify_db <file> — 成功时把 JSON 报告写到 stdout 并返回 0。
yn_verify_db() {
  local file="$1" out="" rc=0
  if [ ! -f "$file" ] || [ ! -s "$file" ]; then
    yn_err "数据库文件不存在或为空：$file"
    return 1
  fi
  if [ -n "${YN_VERIFY_BIN:-}" ] && [ -x "${YN_VERIFY_BIN}" ]; then
    out="$("$YN_VERIFY_BIN" -verify-backup "$file" 2>&1)" || rc=$?
  elif [ -x "$YN_ROOT/bin/yunote" ]; then
    out="$("$YN_ROOT/bin/yunote" -verify-backup "$file" 2>&1)" || rc=$?
  else
    local image dir base uid gid
    image="$(yn_image)"
    dir="$(cd "$(dirname "$file")" && pwd)"
    base="$(basename "$file")"
    if [ "$(id -u)" = "0" ]; then
      # 以容器内普通用户 1000 运行校验 CLI，临时目录同步交给该用户读取
      uid=1000
      gid=1000
      chown -R "$uid:$gid" "$dir" 2>/dev/null || true
    else
      uid="$(id -u)"
      gid="$(id -g)"
    fi
    out="$(docker run --rm --user "$uid:$gid" --entrypoint /app/yunote \
      -v "$dir:/verify:ro" "$image" -verify-backup "/verify/$base" 2>&1)" || rc=$?
  fi
  printf '%s\n' "$out"
  [ "$rc" = 0 ] || return 1
  printf '%s' "$out" | grep -q '"ok": true' || return 1
  return 0
}

# ---------------------------------------------------------------------------
# 安全解压
# ---------------------------------------------------------------------------

# yn_safe_extract <archive> <dest> — 只接受四个固定名称的普通文件；
# 拒绝绝对路径、目录穿越、重复条目、链接与特殊文件。
yn_safe_extract() {
  local archive="$1" dest="$2"
  [ -f "$archive" ] || { yn_err "归档不存在：$archive"; return 1; }
  [ -s "$archive" ] || { yn_err "归档为空：$archive"; return 1; }

  local listing line type name seen=" "
  listing="$(LC_ALL=C tar -tvzf "$archive" 2>/dev/null)" || {
    yn_err "无法读取归档（不是有效的 tar.gz）：$archive"
    return 1
  }
  [ -n "$listing" ] || { yn_err "归档中没有文件：$archive"; return 1; }

  while IFS= read -r line; do
    [ -n "$line" ] || continue
    type="${line:0:1}"
    if [ "$type" != "-" ]; then
      yn_err "归档包含不允许的条目类型（${type}）：拒绝目录、链接或特殊文件"
      return 1
    fi
    name="${line##* }"
    case "$name" in
      yunote.db | session.key | manifest.txt | report.json) ;;
      *)
        yn_err "归档包含不允许的路径或条目：$name（拒绝绝对路径、目录穿越与未知文件）"
        return 1
        ;;
    esac
    case "$seen" in
      *" $name "*)
        yn_err "归档包含重复条目：$name"
        return 1
        ;;
    esac
    seen="${seen}${name} "
  done <<<"$listing"

  local f
  for f in "${YN_REQUIRED_FILES[@]}"; do
    case "$seen" in
      *" $f "*) ;;
      *)
        if [ "$f" = "session.key" ]; then
          yn_err "归档缺少必需文件：session.key（旧版本备份缺少会话密钥，禁止常规恢复；请重新创建备份）"
        else
          yn_err "归档缺少必需文件：$f"
        fi
        return 1
        ;;
    esac
  done

  mkdir -p "$dest" || { yn_err "无法创建解压目录"; return 1; }
  chmod 700 "$dest" 2>/dev/null || true
  if ! LC_ALL=C tar -xzf "$archive" -C "$dest" --no-same-owner --no-same-permissions \
    yunote.db session.key manifest.txt report.json 2>/dev/null; then
    yn_err "解压失败：$archive"
    return 1
  fi
  for f in "${YN_REQUIRED_FILES[@]}"; do
    if [ -L "$dest/$f" ] || [ ! -f "$dest/$f" ]; then
      yn_err "解压结果异常（不是普通文件）：$f"
      return 1
    fi
    if [ ! -s "$dest/$f" ]; then
      yn_err "必需文件为空：$f"
      return 1
    fi
    chmod 600 "$dest/$f" 2>/dev/null || true
  done
  return 0
}

# yn_extract_safety <archive> <dest> — 恢复前安全备份是我们自己生成的完整
# data 目录快照（可能含 -wal / -shm），只允许 data/ 下的普通文件与目录。
yn_extract_safety() {
  local archive="$1" dest="$2"
  [ -f "$archive" ] || { yn_err "安全备份不存在：$archive"; return 1; }
  [ -s "$archive" ] || { yn_err "安全备份为空：$archive"; return 1; }

  local listing line type name
  listing="$(LC_ALL=C tar -tvzf "$archive" 2>/dev/null)" || {
    yn_err "无法读取安全备份：$archive"
    return 1
  }
  [ -n "$listing" ] || { yn_err "安全备份中没有文件：$archive"; return 1; }

  while IFS= read -r line; do
    [ -n "$line" ] || continue
    type="${line:0:1}"
    name="${line##* }"
    case "$type" in
      d)
        case "$name" in
          data | data/) ;;
          *) yn_err "安全备份包含不允许的目录：$name"; return 1 ;;
        esac
        ;;
      -)
        case "$name" in
          data/*) ;;
          *) yn_err "安全备份包含不允许的路径：$name"; return 1 ;;
        esac
        case "/$name/" in
          *"/../"* | *"/./"*)
            yn_err "安全备份包含目录穿越路径：$name"
            return 1
            ;;
        esac
        ;;
      *)
        yn_err "安全备份包含不允许的条目类型（${type}）：$name"
        return 1
        ;;
    esac
  done <<<"$listing"

  mkdir -p "$dest" || { yn_err "无法创建安全备份解压目录"; return 1; }
  chmod 700 "$dest" 2>/dev/null || true
  if ! LC_ALL=C tar -xzf "$archive" -C "$dest" --no-same-owner --no-same-permissions 2>/dev/null; then
    yn_err "安全备份解压失败：$archive"
    return 1
  fi
  [ -d "$dest/data" ] || { yn_err "安全备份缺少 data 目录"; return 1; }
  return 0
}

# ---------------------------------------------------------------------------
# 备份归档完整校验
# ---------------------------------------------------------------------------

# yn_verify_archive <archive> <workdir>
# 成功时把解压结果留在 <workdir>/extract，并输出一行校验摘要。
yn_verify_archive() {
  local archive="$1" work="$2"
  local extract="$work/extract" mf k c v fmt want got
  local pair key file

  yn_safe_extract "$archive" "$extract" || return 1
  mf="$extract/manifest.txt"

  for k in "${YN_REQUIRED_MANIFEST_KEYS[@]}"; do
    c="$(grep -c "^${k}=" "$mf" || true)"
    if [ "$c" != "1" ]; then
      yn_err "清单字段 ${k} 缺失或重复（出现 ${c:-0} 次）"
      return 1
    fi
    v="$(yn_manifest_get "$mf" "$k")"
    if [ -z "$v" ]; then
      yn_err "清单字段 ${k} 为空"
      return 1
    fi
  done

  fmt="$(yn_manifest_get "$mf" backup_format_version)"
  if [ "$fmt" != "$YN_BACKUP_FORMAT_VERSION" ]; then
    yn_err "不支持的备份格式版本：${fmt}（当前支持 ${YN_BACKUP_FORMAT_VERSION}）；旧版备份缺少必要校验字段，禁止直接恢复"
    return 1
  fi

  for pair in "db_sha256:yunote.db" "session_key_sha256:session.key" "report_sha256:report.json"; do
    key="${pair%%:*}"
    file="${pair##*:}"
    want="$(yn_manifest_get "$mf" "$key")"
    got="$(sha256_of "$extract/$file")"
    if [ "$want" != "$got" ]; then
      yn_err "${file} 的 SHA256 不匹配（清单 ${want}，实际 ${got}）"
      return 1
    fi
  done

  if ! tr -d '\r\n' <"$extract/session.key" | grep -Eq '^[0-9a-f]{64}$'; then
    yn_err "session.key 格式无效（应为 64 位十六进制）"
    return 1
  fi

  local rep="$extract/report.json"
  if [ "$(yn_json_bool "$rep" ok)" != "true" ]; then
    yn_err "report.json 显示备份未成功：$(yn_json_str "$rep" error)"
    return 1
  fi
  if [ "$(yn_json_str "$rep" integrity)" != "ok" ]; then
    yn_err "report.json 完整性状态不是 ok"
    return 1
  fi
  local rnotes rver rid rsha
  rnotes="$(yn_json_num "$rep" notes)"
  rver="$(yn_json_str "$rep" schemaVersion)"
  rid="$(yn_json_num "$rep" sampleNoteId)"
  rsha="$(yn_json_str "$rep" sampleNoteSha256)"
  if [ "$rnotes" != "$(yn_manifest_get "$mf" notes)" ]; then
    yn_err "report.json 的便签数与清单不一致"
    return 1
  fi
  if [ "$rver" != "$(yn_manifest_get "$mf" schema_version)" ]; then
    yn_err "report.json 的 schema 版本与清单不一致"
    return 1
  fi
  local msid msha
  msid="$(yn_manifest_get "$mf" sample_note_id)"
  msha="$(yn_manifest_get "$mf" sample_note_sha256)"
  [ -n "$msid" ] || msid=0
  if [ "${rid:-0}" != "$msid" ] || [ "${rsha:-}" != "${msha:-}" ]; then
    yn_err "report.json 的样本便签信息与清单不一致"
    return 1
  fi

  # 用 Go 校验程序检查 SQLite 完整性、表结构、schema 版本、便签数与样本摘要
  local out vnotes vschema vid vsha
  out="$(yn_verify_db "$extract/yunote.db")" || {
    yn_err "数据库校验失败：$archive"
    printf '%s\n' "$out" >&2
    return 1
  }
  vnotes="$(printf '%s' "$out" | sed -n 's/.*"notes": *\([0-9][0-9]*\).*/\1/p' | head -n1)"
  vschema="$(printf '%s' "$out" | sed -n 's/.*"schemaVersion": *"\([^"]*\)".*/\1/p' | head -n1)"
  vid="$(printf '%s' "$out" | sed -n 's/.*"sampleNoteId": *\([0-9][0-9]*\).*/\1/p' | head -n1)"
  vsha="$(printf '%s' "$out" | sed -n 's/.*"sampleNoteSha256": *"\([^"]*\)".*/\1/p' | head -n1)"

  if [ "$vnotes" != "$(yn_manifest_get "$mf" notes)" ]; then
    yn_err "数据库便签数与清单不一致（清单 $(yn_manifest_get "$mf" notes)，实际 ${vnotes:-?}）"
    return 1
  fi
  if [ "$vschema" != "$(yn_manifest_get "$mf" schema_version)" ]; then
    yn_err "数据库 schema 版本与清单不一致（清单 $(yn_manifest_get "$mf" schema_version)，实际 ${vschema:-?}）"
    return 1
  fi
  if [ "$vnotes" = "0" ]; then
    if [ "${vsha:-}" != "" ]; then
      yn_err "空库不应包含样本便签摘要"
      return 1
    fi
  else
    if [ -z "${vsha:-}" ]; then
      yn_err "非空库缺少样本便签摘要"
      return 1
    fi
    if [ "${vid:-0}" != "$(yn_manifest_get "$mf" sample_note_id)" ] ||
      [ "$vsha" != "$(yn_manifest_get "$mf" sample_note_sha256)" ]; then
      yn_err "样本便签与清单不一致（备份内容可能被修改）"
      return 1
    fi
    if [ "$vsha" != "$rsha" ] || [ "${vid:-0}" != "${rid:-0}" ]; then
      yn_err "样本便签与 report.json 不一致"
      return 1
    fi
  fi

  yn_say "校验通过：version=$(yn_manifest_get "$mf" version) created_at=$(yn_manifest_get "$mf" created_at) schema=${vschema} notes=${vnotes} db_sha256=$(yn_manifest_get "$mf" db_sha256)"
  return 0
}

# ---------------------------------------------------------------------------
# 数据目录权限
# ---------------------------------------------------------------------------

# 修正并验证数据目录权限（容器以 1000:1000 运行）。失败返回非零。
yn_fix_data_perms() {
  local data f owner mode
  data="$(yn_host_data)"
  if [ ! -d "$data" ]; then
    yn_err "数据目录不存在：$data"
    return 1
  fi
  if [ "$(id -u)" = "0" ]; then
    if ! chown -R 1000:1000 "$data"; then
      yn_err "无法将 $data 的所有权修正为 1000:1000"
      return 1
    fi
  fi
  if ! chmod 700 "$data"; then
    yn_err "无法设置 $data 权限为 700"
    return 1
  fi
  for f in yunote.db session.key yunote.db-wal yunote.db-shm; do
    if [ -e "$data/$f" ]; then
      chmod 600 "$data/$f" || {
        yn_err "无法设置 $data/$f 权限为 600"
        return 1
      }
    fi
  done
  owner="$(stat -c '%u:%g' "$data" 2>/dev/null || echo unknown)"
  if [ "$owner" != "1000:1000" ]; then
    yn_err "数据目录 $data 的所有者是 ${owner}，容器需要 1000:1000（请以 root 执行 chown -R 1000:1000 $data 后重试）"
    return 1
  fi
  if [ -e "$data/session.key" ]; then
    mode="$(stat -c '%a' "$data/session.key" 2>/dev/null || echo unknown)"
    if [ "$mode" != "600" ]; then
      yn_err "$data/session.key 权限为 ${mode}，应为 600"
      return 1
    fi
  fi
  return 0
}
