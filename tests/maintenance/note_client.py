#!/usr/bin/env python3
"""YuNote 维护测试用最小 API 客户端（仅标准库）。

用法：
  note_client.py create <base> <body> <cookie_file> [--lock view|edit] [--password PW]
  note_client.py check  <base> <slug> <cookie_file> <expected_body>
  note_client.py update <base> <slug> <cookie_file> <new_body>
  note_client.py unlock <base> <slug> <cookie_file> <password> <expected_body>

所有命令成功时退出码为 0 并输出必要信息（slug / ok），失败时向 stderr 说明原因并以非 0 退出。
"""

import http.cookiejar
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def opener_for(jar):
    return urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), NoRedirect())


def request(opener, method, url, data=None, headers=None):
    hdrs = {"Accept": "application/json"}
    body = None
    if data is not None:
        body = json.dumps(data).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(url, data=body, headers=hdrs, method=method)
    try:
        with opener.open(req, timeout=15) as resp:
            return resp.status, dict(resp.headers), resp.read().decode("utf-8")
    except urllib.error.HTTPError as exc:
        return exc.code, dict(exc.headers), exc.read().decode("utf-8", "replace")


def fail(msg):
    print("client error: " + msg, file=sys.stderr)
    sys.exit(1)


def load_jar(path):
    jar = http.cookiejar.MozillaCookieJar(path)
    if os.path.exists(path):
        try:
            jar.load(ignore_discard=True, ignore_expires=True)
        except (OSError, http.cookiejar.LoadError):
            pass
    return jar


def save_jar(jar, path):
    jar.save(ignore_discard=True, ignore_expires=True)
    try:
        os.chmod(path, 0o600)
    except OSError:
        pass


def csrf_token(jar, base):
    for c in jar:
        if c.name == "yn_csrf" and c.value:
            return c.value
    status, _, _ = request(opener_for(jar), "GET", base + "/api/config")
    if status != 200:
        fail("无法获取 CSRF Cookie（HTTP %s）" % status)
    for c in jar:
        if c.name == "yn_csrf" and c.value:
            return c.value
    fail("响应中没有 yn_csrf Cookie")


def cmd_create(args):
    base, body, cookie_path = args[0], args[1], args[2]
    lock_mode = "none"
    password = ""
    rest = args[3:]
    i = 0
    while i < len(rest):
        if rest[i] == "--lock":
            lock_mode = rest[i + 1]
            i += 2
        elif rest[i] == "--password":
            password = rest[i + 1]
            i += 2
        else:
            fail("未知参数: " + rest[i])

    jar = http.cookiejar.MozillaCookieJar(cookie_path)
    op = opener_for(jar)
    status, headers, _ = request(op, "GET", base + "/")
    if status not in (301, 302, 303, 307, 308):
        fail("GET / 未返回重定向（HTTP %s）" % status)
    loc = headers.get("Location") or headers.get("location") or ""
    m = re.match(r"^/([A-Za-z0-9_-]+)#new=(.+)$", loc)
    if not m:
        fail("重定向地址格式异常: %r" % loc)
    slug, ticket = m.group(1), m.group(2)

    tok = csrf_token(jar, base)
    payload = {"slug": slug, "ticket": ticket, "body": body, "lockMode": lock_mode}
    if password:
        payload["password"] = password
    status, _, text = request(
        op,
        "POST",
        base + "/api/notes",
        payload,
        {"Origin": base, "X-YN-CSRF": tok},
    )
    if status != 201:
        fail("创建便签失败（HTTP %s）: %s" % (status, text))
    data = json.loads(text)
    save_jar(jar, cookie_path)
    if data.get("recoveryCode"):
        rec = cookie_path + ".recovery"
        with open(rec, "w", encoding="utf-8") as fh:
            fh.write(data["recoveryCode"])
        os.chmod(rec, 0o600)
    print(slug)


def get_note(jar, base, slug):
    op = opener_for(jar)
    status, _, text = request(op, "GET", base + "/api/notes/" + slug)
    if status != 200:
        fail("读取便签 %s 失败（HTTP %s）: %s" % (slug, status, text))
    return json.loads(text)


def cmd_check(args):
    base, slug, cookie_path, expected = args[0], args[1], args[2], args[3]
    jar = load_jar(cookie_path)
    data = get_note(jar, base, slug)
    if data.get("body") != expected:
        fail("便签正文不符：期望 %r，实际 %r" % (expected, data.get("body")))
    if not data.get("canEdit"):
        fail("创建者凭据无效：canEdit=false（isOwner=%r）" % data.get("isOwner"))
    print("ok slug=%s revision=%s" % (slug, data.get("revision")))


def cmd_update(args):
    base, slug, cookie_path, new_body = args[0], args[1], args[2], args[3]
    jar = load_jar(cookie_path)
    data = get_note(jar, base, slug)
    rev = data.get("revision")
    if rev is None:
        fail("便签不可读，无法更新")
    tok = csrf_token(jar, base)
    op = opener_for(jar)
    status, _, text = request(
        op,
        "PUT",
        base + "/api/notes/" + slug,
        {"body": new_body, "revision": rev},
        {"Origin": base, "X-YN-CSRF": tok},
    )
    if status != 200:
        fail("更新便签失败（HTTP %s）: %s" % (status, text))
    save_jar(jar, cookie_path)
    print("ok")


def cmd_unlock(args):
    base, slug, cookie_path, password, expected = args[0], args[1], args[2], args[3], args[4]
    jar = http.cookiejar.MozillaCookieJar(cookie_path)
    tok = csrf_token(jar, base)
    op = opener_for(jar)
    status, _, text = request(
        op,
        "POST",
        base + "/api/notes/" + slug + "/unlock",
        {"password": password},
        {"Origin": base, "X-YN-CSRF": tok},
    )
    if status != 200:
        fail("解锁失败（HTTP %s）: %s" % (status, text))
    data = json.loads(text)
    if data.get("body") != expected:
        fail("解锁后正文不符：期望 %r，实际 %r" % (expected, data.get("body")))
    if not data.get("canEdit"):
        fail("解锁后仍不可编辑")
    save_jar(jar, cookie_path)
    print("ok")


def main(argv):
    if len(argv) < 2:
        fail("缺少子命令")
    cmd, args = argv[1], argv[2:]
    if cmd == "create" and len(args) >= 3:
        cmd_create(args)
    elif cmd == "check" and len(args) == 4:
        cmd_check(args)
    elif cmd == "update" and len(args) == 4:
        cmd_update(args)
    elif cmd == "unlock" and len(args) == 5:
        cmd_unlock(args)
    else:
        fail("用法错误: " + " ".join(argv))


if __name__ == "__main__":
    main(sys.argv)
