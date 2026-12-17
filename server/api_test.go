package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type testEnv struct {
	t     *testing.T
	srv   *Server
	ts    *httptest.Server
	store *Store
	cfg   Config
}

func newEnv(t *testing.T, tweak func(*Config)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		Addr:               "127.0.0.1:0",
		DataDir:            dir,
		DBPath:             dir + "/test.db",
		SecretKeyPath:      dir + "/session.key",
		AllowCreate:        true,
		MaxBodyBytes:       1 << 20,
		SessionTTL:         12 * time.Hour,
		OwnerTTL:           180 * 24 * time.Hour,
		TicketTTL:          30 * time.Minute,
		CookieSecure:       "false",
		RateCreatePerMin:   1000,
		RateWritePerMin:    10000,
		RateUnlockPer15Min: 1000,
		RateUnlockIPPer15:  1000,
		RateRecoverPer15:   1000,
		ArgonMemoryKiB:     8 * 1024,
		ArgonTime:          1,
		ArgonThreads:       1,
	}
	if tweak != nil {
		tweak(&cfg)
	}
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	secret, err := loadOrCreateSecret(cfg.SecretKeyPath)
	if err != nil {
		t.Fatalf("secret: %v", err)
	}
	static, err := embeddedStatic()
	if err != nil {
		t.Fatalf("static: %v", err)
	}
	srv, err := NewServer(cfg, store, secret, static)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(func() {
		ts.Close()
		store.Close()
	})
	return &testEnv{t: t, srv: srv, ts: ts, store: store, cfg: cfg}
}

type testClient struct {
	t    *testing.T
	base string
	jar  http.CookieJar
	http *http.Client
}

func (e *testEnv) client() *testClient {
	jar, _ := cookiejar.New(nil)
	return &testClient{
		t:    e.t,
		base: e.ts.URL,
		jar:  jar,
		http: &http.Client{
			Jar: jar,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *testClient) cookie(name string) string {
	u, _ := url.Parse(c.base)
	for _, ck := range c.jar.Cookies(u) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

func (c *testClient) do(method, path string, body any, headers map[string]string) (int, []byte, http.Header) {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			reader = strings.NewReader(v)
		default:
			buf, err := json.Marshal(v)
			if err != nil {
				c.t.Fatalf("marshal: %v", err)
			}
			reader = bytes.NewReader(buf)
		}
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		c.t.Fatalf("request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", c.base)
		if tok := c.cookie("yn_csrf"); tok != "" {
			req.Header.Set(csrfHeader, tok)
		}
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data, resp.Header
}

func (c *testClient) json(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	status, data, _ := c.do(method, path, body, nil)
	out := map[string]any{}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return status, out
}

func (c *testClient) ensureCSRF() string {
	if tok := c.cookie("yn_csrf"); tok != "" {
		return tok
	}
	c.do(http.MethodGet, "/api/config", nil, nil)
	return c.cookie("yn_csrf")
}

// newSlug follows "/" like a browser and returns the slug plus creation ticket.
func (c *testClient) newSlug() (string, string) {
	c.t.Helper()
	status, _, hdr := c.do(http.MethodGet, "/", nil, nil)
	if status != http.StatusFound {
		c.t.Fatalf("GET / status = %d, want 302", status)
	}
	loc := hdr.Get("Location")
	parts := strings.SplitN(strings.TrimPrefix(loc, "/"), "#new=", 2)
	if len(parts) != 2 {
		c.t.Fatalf("unexpected redirect location %q", loc)
	}
	return parts[0], parts[1]
}

func (c *testClient) createNote(body, lockMode, password string) (string, map[string]any) {
	c.t.Helper()
	slug, ticket := c.newSlug()
	c.ensureCSRF()
	status, out := c.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": ticket, "body": body, "lockMode": lockMode, "password": password,
	})
	if status != http.StatusCreated {
		c.t.Fatalf("create status = %d body=%v", status, out)
	}
	return slug, out
}

func noteCount(t *testing.T, e *testEnv) int {
	t.Helper()
	var n int
	if err := e.store.db.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&n); err != nil {
		t.Fatalf("count notes: %v", err)
	}
	return n
}

func TestHealthAndConfig(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	status, out := c.json(http.MethodGet, "/api/health", nil)
	if status != 200 || out["status"] != "ok" || out["version"] != Version {
		t.Fatalf("health = %d %v", status, out)
	}
	status, out = c.json(http.MethodGet, "/api/config", nil)
	if status != 200 || out["allowCreate"] != true || out["maxBytes"].(float64) != 1<<20 {
		t.Fatalf("config = %d %v", status, out)
	}
	_, _, hdr := c.do(http.MethodGet, "/api/health", nil, nil)
	if !strings.Contains(hdr.Get("Cache-Control"), "no-store") {
		t.Fatalf("health cache-control = %q", hdr.Get("Cache-Control"))
	}
	if hdr.Get("X-Robots-Tag") == "" || hdr.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing privacy headers: %v", hdr)
	}
}

func TestBlankVisitsDoNotCreateRecords(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	for i := 0; i < 5; i++ {
		slug, _ := c.newSlug()
		if !validSlug(slug) || len(slug) != slugLength {
			t.Fatalf("bad slug %q", slug)
		}
		status, _ := c.json(http.MethodGet, "/api/notes/"+slug, nil)
		if status != http.StatusNotFound {
			t.Fatalf("uncreated slug returned %d", status)
		}
	}
	if n := noteCount(t, e); n != 0 {
		t.Fatalf("blank visits created %d records", n)
	}
}

func TestCreateUpdateConflictAndPersist(t *testing.T) {
	e := newEnv(t, nil)
	a := e.client()
	slug, out := a.createNote("第一行\n  缩进的代码", "none", "")
	if out["revision"].(float64) != 1 || out["canEdit"] != true || out["isOwner"] != true {
		t.Fatalf("create payload = %v", out)
	}
	if out["recoveryCode"] != nil {
		t.Fatalf("unprotected note must not return a recovery code")
	}

	// Second browser sees the same content.
	b := e.client()
	b.ensureCSRF()
	status, got := b.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || got["body"] != "第一行\n  缩进的代码" || got["isOwner"] != false || got["canEdit"] != true {
		t.Fatalf("other browser read = %d %v", status, got)
	}

	// Revision-checked save.
	status, upd := a.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "v2", "revision": 1})
	if status != 200 || upd["revision"].(float64) != 2 {
		t.Fatalf("update = %d %v", status, upd)
	}

	// Stale revision from the other browser must conflict and return cloud body.
	status, conflict := b.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "local-b", "revision": 1})
	if status != http.StatusConflict || conflict["error"] != "conflict" || conflict["body"] != "v2" || conflict["revision"].(float64) != 2 {
		t.Fatalf("conflict = %d %v", status, conflict)
	}
	// Overwrite with the latest revision succeeds.
	status, upd = b.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "local-b", "revision": 2})
	if status != 200 || upd["revision"].(float64) != 3 {
		t.Fatalf("overwrite = %d %v", status, upd)
	}
	// Existing note can be saved empty (not deleted).
	status, upd = a.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "", "revision": 3})
	if status != 200 || upd["revision"].(float64) != 4 {
		t.Fatalf("empty save = %d %v", status, upd)
	}
	status, got = a.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || got["body"] != "" {
		t.Fatalf("after empty save = %d %v", status, got)
	}
}

func TestConcurrentWritersOneWins(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	slug, _ := c.createNote("base", "none", "")
	tok := c.cookie("yn_csrf")
	var wg sync.WaitGroup
	results := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{"body": "writer-" + string(rune('a'+i)), "revision": 1})
			req, _ := http.NewRequest(http.MethodPut, e.ts.URL+"/api/notes/"+slug, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", e.ts.URL)
			req.Header.Set(csrfHeader, tok)
			req.Header.Set("Cookie", "yn_csrf="+tok)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results[i] = -1
				return
			}
			defer resp.Body.Close()
			results[i] = resp.StatusCode
		}(i)
	}
	wg.Wait()
	okCount, conflictCount := 0, 0
	for _, s := range results {
		switch s {
		case 200:
			okCount++
		case 409:
			conflictCount++
		default:
			t.Fatalf("unexpected status %d", s)
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("want one 200 and one 409, got %v", results)
	}
}

func TestTicketBoundToBrowserAndSlug(t *testing.T) {
	e := newEnv(t, nil)
	a := e.client()
	slug, ticket := a.newSlug()
	a.ensureCSRF()

	b := e.client()
	b.ensureCSRF()
	status, out := b.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": ticket, "body": "hijack", "lockMode": "none",
	})
	if status != http.StatusForbidden || out["error"] != "invalid_ticket" {
		t.Fatalf("foreign ticket = %d %v", status, out)
	}
	// Same browser, different slug.
	status, out = a.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": "abcdefghjkmp", "ticket": ticket, "body": "x", "lockMode": "none",
	})
	if status != http.StatusForbidden || out["error"] != "invalid_ticket" {
		t.Fatalf("wrong slug ticket = %d %v", status, out)
	}
	// Expired ticket.
	expired := signTicket(e.srv.secret, slug, a.cookie("yn_cid"), time.Now().Add(-time.Minute).Unix())
	status, out = a.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": expired, "body": "x", "lockMode": "none",
	})
	if status != http.StatusForbidden || out["error"] != "invalid_ticket" {
		t.Fatalf("expired ticket = %d %v", status, out)
	}
	if n := noteCount(t, e); n != 0 {
		t.Fatalf("invalid tickets created %d notes", n)
	}
	// Valid ticket still works.
	status, out = a.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": ticket, "body": "mine", "lockMode": "none",
	})
	if status != http.StatusCreated {
		t.Fatalf("valid create = %d %v", status, out)
	}
	// Existing notes cannot be re-created through the create endpoint.
	status, out = a.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": ticket, "body": "overwrite", "lockMode": "none",
	})
	if status != http.StatusConflict || out["error"] != "slug_taken" {
		t.Fatalf("recreate existing = %d %v", status, out)
	}
}

func TestEmptyCreateRejected(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	slug, ticket := c.newSlug()
	c.ensureCSRF()
	status, out := c.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug, "ticket": ticket, "body": "", "lockMode": "none",
	})
	if status != http.StatusBadRequest || out["error"] != "empty" {
		t.Fatalf("empty create = %d %v", status, out)
	}
	if n := noteCount(t, e); n != 0 {
		t.Fatalf("empty create wrote a record")
	}
}

func TestUnknownSlugNeverAutoCreates(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.ensureCSRF()
	status, _ := c.json(http.MethodGet, "/api/notes/zzzzzzzzzzzz", nil)
	if status != 404 {
		t.Fatalf("GET unknown = %d", status)
	}
	status, _ = c.json(http.MethodPut, "/api/notes/zzzzzzzzzzzz", map[string]any{"body": "x", "revision": 1})
	if status != 404 {
		t.Fatalf("PUT unknown = %d", status)
	}
	if n := noteCount(t, e); n != 0 {
		t.Fatalf("unknown slug created a record")
	}
}

func TestEditLockPermissions(t *testing.T) {
	e := newEnv(t, nil)
	owner := e.client()
	slug, created := owner.createNote("hello", "none", "")
	if created["canEdit"] != true {
		t.Fatalf("created payload = %v", created)
	}
	// Owner protects the note with an edit password.
	status, prot := owner.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{
		"lockMode": "edit", "newPassword": "密码password123",
	})
	if status != 200 || prot["lockMode"] != "edit" || prot["recoveryCode"] == nil {
		t.Fatalf("protect = %d %v", status, prot)
	}
	recovery := prot["recoveryCode"].(string)

	// Owner keeps editing without re-entering the password.
	status, upd := owner.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "hello owner", "revision": 1})
	if status != 200 {
		t.Fatalf("owner edit after protect = %d %v", status, upd)
	}

	guest := e.client()
	guest.ensureCSRF()
	status, got := guest.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || got["body"] != "hello owner" || got["canEdit"] != false || got["locked"] != false {
		t.Fatalf("guest read edit-locked = %d %v", status, got)
	}
	status, out := guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "nope", "revision": 2})
	if status != http.StatusForbidden || out["error"] != "locked" {
		t.Fatalf("guest write edit-locked = %d %v", status, out)
	}
	// Guest cannot manage protection or delete.
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{
		"lockMode": "none", "currentPassword": "密码password123",
	})
	if status != http.StatusForbidden || out["error"] != "forbidden" {
		t.Fatalf("guest protection = %d %v", status, out)
	}
	status, out = guest.json(http.MethodDelete, "/api/notes/"+slug, map[string]any{"password": "密码password123"})
	if status != http.StatusForbidden || out["error"] != "forbidden" {
		t.Fatalf("guest delete = %d %v", status, out)
	}
	// Wrong password fails, correct unlocks editing.
	status, out = guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "wrong-password"})
	if status != http.StatusUnauthorized || out["error"] != "bad_password" {
		t.Fatalf("wrong password = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "密码password123"})
	if status != 200 || out["canEdit"] != true || out["unlocked"] != true {
		t.Fatalf("unlock = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "hello guest", "revision": 2})
	if status != 200 {
		t.Fatalf("guest edit after unlock = %d %v", status, out)
	}
	// Manual relock drops the unlock session.
	status, out = guest.json(http.MethodPost, "/api/notes/"+slug+"/lock", map[string]any{})
	if status != 200 {
		t.Fatalf("lock = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "again", "revision": 3})
	if status != http.StatusForbidden {
		t.Fatalf("write after relock = %d %v", status, out)
	}
	// Recovery code restores management on a fresh browser but does not
	// bypass the edit password.
	third := e.client()
	third.ensureCSRF()
	status, out = third.json(http.MethodPost, "/api/notes/"+slug+"/recover", map[string]any{"recoveryCode": recovery})
	if status != 200 || out["isOwner"] != true || out["recoveryCode"] == recovery {
		t.Fatalf("recover = %d %v", status, out)
	}
	newRecovery := out["recoveryCode"].(string)
	status, got = third.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || got["isOwner"] != true || got["canEdit"] != false {
		t.Fatalf("recovered owner read = %d %v", status, got)
	}
	// Old recovery code is rotated.
	status, out = third.json(http.MethodPost, "/api/notes/"+slug+"/recover", map[string]any{"recoveryCode": recovery})
	if status != http.StatusForbidden || out["error"] != "bad_recovery" {
		t.Fatalf("old recovery = %d %v", status, out)
	}
	// Old owner browser lost management.
	status, out = owner.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{
		"lockMode": "none", "currentPassword": "密码password123",
	})
	if status != http.StatusForbidden || out["error"] != "forbidden" {
		t.Fatalf("old owner protection = %d %v", status, out)
	}
	// New owner can change the password with the old one, revoking guests.
	status, out = third.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{
		"currentPassword": "密码password123", "lockMode": "edit", "newPassword": "新密码newpass456",
	})
	if status != 200 {
		t.Fatalf("rotate password = %d %v", status, out)
	}
	if out["recoveryCode"] != nil {
		t.Fatalf("recovery code must only be shown once")
	}
	// Guest's old unlock session was revoked by the password change.
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "stale", "revision": 3})
	if status != http.StatusForbidden {
		t.Fatalf("guest write after password change = %d %v", status, out)
	}
	// New recovery code works and remains single-use.
	status, out = third.json(http.MethodPost, "/api/notes/"+slug+"/recover", map[string]any{"recoveryCode": newRecovery})
	if status != 200 {
		t.Fatalf("new recovery = %d %v", status, out)
	}
}

func TestViewLockHidesContentEverywhere(t *testing.T) {
	e := newEnv(t, nil)
	owner := e.client()
	secretText := "绝密内容-top-secret-42"
	slug, created := owner.createNote(secretText, "view", "viewpass123")
	if created["recoveryCode"] == nil || created["canEdit"] != true {
		t.Fatalf("create view-locked = %v", created)
	}
	// The creator stays unlocked right after creating a protected note.
	status, upd := owner.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": secretText + " v2", "revision": 1})
	if status != 200 {
		t.Fatalf("owner edit right after protected create = %d %v", status, upd)
	}
	status, upd = owner.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": secretText, "revision": 2})
	if status != 200 {
		t.Fatalf("owner restore = %d %v", status, upd)
	}

	guest := e.client()
	guest.ensureCSRF()
	status, raw, _ := guest.do(http.MethodGet, "/api/notes/"+slug, nil, nil)
	if status != 200 {
		t.Fatalf("guest GET = %d", status)
	}
	if strings.Contains(string(raw), secretText) || strings.Contains(string(raw), "top-secret") {
		t.Fatalf("locked response leaked content: %s", raw)
	}
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if got["locked"] != true || got["canEdit"] != false || got["body"] != nil || got["revision"] != nil || got["updatedAt"] != nil {
		t.Fatalf("locked payload = %v", got)
	}
	// The page HTML must not embed the note either.
	_, page, _ := guest.do(http.MethodGet, "/"+slug, nil, nil)
	if strings.Contains(string(page), secretText) {
		t.Fatalf("page HTML leaked note body")
	}
	// Writes and unlocks require the password.
	status, out := guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "x", "revision": 1})
	if status != http.StatusForbidden || out["error"] != "locked" {
		t.Fatalf("guest write view-locked = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "wrong"})
	if status != 401 {
		t.Fatalf("wrong unlock = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "viewpass123"})
	if status != 200 || out["body"] != secretText || out["canEdit"] != true {
		t.Fatalf("unlock view = %d %v", status, out)
	}
	// Unlocked guest may edit but still cannot manage the note.
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": secretText + "!", "revision": 3})
	if status != 200 {
		t.Fatalf("guest edit = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{"lockMode": "none"})
	if status != http.StatusForbidden {
		t.Fatalf("guest protection = %d %v", status, out)
	}

	// Removing protection requires the current password and relocks everyone.
	status, out = owner.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{"lockMode": "none", "currentPassword": "bad"})
	if status != http.StatusForbidden || out["error"] != "bad_password" {
		t.Fatalf("remove protection wrong pw = %d %v", status, out)
	}
	status, out = owner.json(http.MethodPut, "/api/notes/"+slug+"/protection", map[string]any{"lockMode": "none", "currentPassword": "viewpass123"})
	if status != 200 || out["lockMode"] != "none" {
		t.Fatalf("remove protection = %d %v", status, out)
	}
	status, out = guest.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || out["locked"] != false || out["canEdit"] != true || out["body"] != secretText+"!" {
		t.Fatalf("after unprotect guest read = %d %v", status, out)
	}
}

func TestUnlockSessionExpiry(t *testing.T) {
	e := newEnv(t, nil)
	owner := e.client()
	slug, _ := owner.createNote("expiring", "view", "password123")
	guest := e.client()
	guest.ensureCSRF()
	status, _ := guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "password123"})
	if status != 200 {
		t.Fatalf("unlock failed: %d", status)
	}
	// Force the session into the past.
	if _, err := e.store.db.Exec(`UPDATE sessions SET expires_at = ? WHERE role = 'unlock'`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	status, out := guest.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || out["locked"] != true || out["body"] != nil {
		t.Fatalf("expired unlock session = %d %v", status, out)
	}
	status, out = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "late", "revision": 1})
	if status != http.StatusForbidden {
		t.Fatalf("expired session write = %d %v", status, out)
	}
}

func TestDeleteRequiresOwnerAndPassword(t *testing.T) {
	e := newEnv(t, nil)
	owner := e.client()
	slug, _ := owner.createNote("to be deleted", "view", "password123")
	guest := e.client()
	guest.ensureCSRF()
	guest.json(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "password123"})

	status, out := owner.json(http.MethodDelete, "/api/notes/"+slug, map[string]any{"password": "wrong"})
	if status != http.StatusForbidden || out["error"] != "bad_password" {
		t.Fatalf("delete wrong pw = %d %v", status, out)
	}
	status, out = owner.json(http.MethodDelete, "/api/notes/"+slug, map[string]any{"password": "password123"})
	if status != 200 || out["deleted"] != true {
		t.Fatalf("delete = %d %v", status, out)
	}
	status, out = guest.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 404 || out["error"] != "not_found" {
		t.Fatalf("deleted note read = %d %v", status, out)
	}
	status, _ = guest.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "zombie", "revision": 1})
	if status != 404 {
		t.Fatalf("deleted note write = %d", status)
	}
	var body string
	if err := e.store.db.QueryRow(`SELECT body FROM notes WHERE slug = ?`, slug).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		t.Fatalf("deleted note still stores body %q", body)
	}
	// Slug stays reserved after deletion.
	status, _ = owner.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 404 {
		t.Fatalf("deleted slug resurrected")
	}
}

func TestCSRFAndOriginChecks(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	slug, _ := c.createNote("csrf", "none", "")
	tok := c.cookie("yn_csrf")

	status, raw, _ := c.do(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "x", "revision": 1}, map[string]string{"Origin": ""})
	if status != http.StatusForbidden || !strings.Contains(string(raw), "bad_origin") {
		t.Fatalf("missing origin = %d %s", status, raw)
	}
	status, raw, _ = c.do(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "x", "revision": 1}, map[string]string{"Origin": "https://evil.example"})
	if status != http.StatusForbidden || !strings.Contains(string(raw), "bad_origin") {
		t.Fatalf("cross origin = %d %s", status, raw)
	}
	status, raw, _ = c.do(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "x", "revision": 1}, map[string]string{csrfHeader: ""})
	if status != http.StatusForbidden || !strings.Contains(string(raw), "bad_csrf") {
		t.Fatalf("missing csrf = %d %s", status, raw)
	}
	status, raw, _ = c.do(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "x", "revision": 1}, map[string]string{csrfHeader: "00000000000000000000000000000000"})
	if status != http.StatusForbidden || !strings.Contains(string(raw), "bad_csrf") {
		t.Fatalf("wrong csrf = %d %s", status, raw)
	}
	status, _, _ = c.do(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "ok", "revision": 1}, map[string]string{csrfHeader: tok})
	if status != 200 {
		t.Fatalf("valid write = %d", status)
	}
}

func TestBodySizeLimit(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	slug, _ := c.createNote("small", "none", "")
	exact := strings.Repeat("a", 1<<20)
	status, out := c.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": exact, "revision": 1})
	if status != 200 {
		t.Fatalf("exact 1MiB rejected: %d %v", status, out)
	}
	tooBig := exact + "a"
	status, out = c.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": tooBig, "revision": 2})
	if status != http.StatusRequestEntityTooLarge || out["error"] != "too_large" {
		t.Fatalf("oversize = %d %v", status, out)
	}
	// Nothing was truncated or stored.
	var rev int64
	var bodyLen int
	if err := e.store.db.QueryRow(`SELECT revision, length(body) FROM notes WHERE slug=?`, slug).Scan(&rev, &bodyLen); err != nil {
		t.Fatal(err)
	}
	if rev != 2 || bodyLen != 1<<20 {
		t.Fatalf("after oversize rev=%d len=%d", rev, bodyLen)
	}
	// Oversize create is rejected too.
	slug2, ticket := c.newSlug()
	status, out = c.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": slug2, "ticket": ticket, "body": tooBig, "lockMode": "none",
	})
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize create = %d %v", status, out)
	}
}

func TestRateLimits(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.RateCreatePerMin = 2
		c.RateUnlockPer15Min = 3
	})
	c := e.client()
	slug, _ := c.createNote("limited", "view", "password123")
	// Third unlock attempt within the window is throttled.
	statuses := []int{}
	for i := 0; i < 4; i++ {
		status, _, hdr := c.do(http.MethodPost, "/api/notes/"+slug+"/unlock", map[string]any{"password": "bad-password"}, nil)
		statuses = append(statuses, status)
		if status == http.StatusTooManyRequests && hdr.Get("Retry-After") == "" {
			t.Fatalf("429 without Retry-After")
		}
	}
	if statuses[0] != 401 || statuses[1] != 401 || statuses[2] != 401 || statuses[3] != http.StatusTooManyRequests {
		t.Fatalf("unlock statuses = %v", statuses)
	}
	// Creation is limited per IP as well (GET / consumes the same budget).
	blocked := 0
	for i := 0; i < 5; i++ {
		status, _, hdr := c.do(http.MethodGet, "/", nil, nil)
		if status == http.StatusTooManyRequests {
			if hdr.Get("Retry-After") == "" {
				t.Fatalf("create 429 without Retry-After")
			}
			blocked++
			continue
		}
		loc := hdr.Get("Location")
		parts := strings.SplitN(strings.TrimPrefix(loc, "/"), "#new=", 2)
		if len(parts) != 2 {
			t.Fatalf("unexpected redirect %q", loc)
		}
		status, _ = c.json(http.MethodPost, "/api/notes", map[string]any{
			"slug": parts[0], "ticket": parts[1], "body": "x", "lockMode": "none",
		})
		if status == http.StatusTooManyRequests {
			blocked++
		}
	}
	if blocked == 0 {
		t.Fatalf("create rate limit never triggered")
	}
}

func TestAllowCreateDisabled(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	slug, _ := c.createNote("existing", "none", "")
	// Flip the switch on the live server config.
	e.srv.cfg.AllowCreate = false
	d := e.client()
	d.ensureCSRF()
	status, _, _ := d.do(http.MethodGet, "/", nil, nil)
	if status != 200 {
		t.Fatalf("GET / with create disabled = %d", status)
	}
	d.do(http.MethodGet, "/", nil, nil)
	ticket := signTicket(e.srv.secret, "newslug12345", d.cookie("yn_cid"), time.Now().Add(time.Minute).Unix())
	status, out := d.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": "newslug12345", "ticket": ticket, "body": "x", "lockMode": "none",
	})
	if status != http.StatusForbidden || out["error"] != "create_disabled" {
		t.Fatalf("create while disabled = %d %v", status, out)
	}
	// Existing shared notes keep working.
	status, out = d.json(http.MethodGet, "/api/notes/"+slug, nil)
	if status != 200 || out["body"] != "existing" || out["canEdit"] != true {
		t.Fatalf("existing note while disabled = %d %v", status, out)
	}
	status, out = d.json(http.MethodPut, "/api/notes/"+slug, map[string]any{"body": "still editable", "revision": 1})
	if status != 200 {
		t.Fatalf("edit while disabled = %d %v", status, out)
	}
}

func TestLogRedaction(t *testing.T) {
	cases := map[string]string{
		"/":                              "/",
		"/abcdefghjkmp":                  "/:note",
		"/api/notes/abcdefghjkmp":        "/api/notes/:note",
		"/api/notes/abcdefghjkmp/unlock": "/api/notes/:note",
		"/api/health":                    "/api/health",
		"/assets/index-abc.js":           "/assets/index-abc.js",
		"/favicon.ico":                   "/favicon.ico",
	}
	for in, want := range cases {
		if got := redactPath(in); got != want {
			t.Errorf("redactPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackupAndVerify(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.createNote("backup me", "none", "")
	dest := t.TempDir() + "/snap.db"
	if err := e.store.BackupTo(context.Background(), dest); err != nil {
		t.Fatalf("backup: %v", err)
	}
	rep := verifyBackupFile(dest)
	if !rep.OK || rep.Notes != 1 || rep.Integrity != "ok" {
		t.Fatalf("verify = %+v", rep)
	}
	if err := e.store.BackupTo(context.Background(), dest); err == nil {
		t.Fatalf("backup overwrote existing file")
	}
	bad := t.TempDir() + "/bad.db"
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := verifyBackupFile(bad); rep.OK {
		t.Fatalf("corrupt backup reported ok")
	}
}

func TestSecurityHeadersOnPages(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	status, _, hdr := c.do(http.MethodGet, "/", nil, nil)
	if status != 302 {
		t.Fatalf("root = %d", status)
	}
	if hdr.Get("Referrer-Policy") != "no-referrer" || hdr.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("root headers = %v", hdr)
	}
	status, _, hdr = c.do(http.MethodGet, "/favicon.ico", nil, nil)
	if status != 200 || hdr.Get("Content-Type") != "image/x-icon" {
		t.Fatalf("favicon = %d %v", status, hdr.Get("Content-Type"))
	}
}

func TestTrustedProxyIPResolution(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		_, n, _ := net.ParseCIDR("10.0.0.0/8")
		c.TrustedProxies = []*net.IPNet{n}
	})
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "10.0.0.5:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.7")
	if ip := e.srv.clientIP(req); ip != "203.0.113.9" {
		t.Fatalf("trusted proxy ip = %q", ip)
	}
	req.RemoteAddr = "198.51.100.4:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if ip := e.srv.clientIP(req); ip != "198.51.100.4" {
		t.Fatalf("untrusted proxy ip = %q", ip)
	}
}

func TestSessionKeyPersists(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/session.key"
	k1, err := loadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := loadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k1, k2) || len(k1) != 32 {
		t.Fatalf("secret key not stable")
	}
}

func TestCustomAddressKK(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.ensureCSRF()
	status, out := c.json(http.MethodPost, "/api/new?slug=kk", nil)
	if status != 200 || out["slug"] != "kk" || noteCount(t, e) != 0 {
		t.Fatalf("custom ticket status %d", status)
	}
	status, _ = c.json(http.MethodPost, "/api/notes", map[string]any{
		"slug": "kk", "ticket": out["ticket"], "body": "hello", "lockMode": "none",
	})
	if status != 201 {
		t.Fatalf("custom save status %d", status)
	}
	status, _ = c.json(http.MethodPost, "/api/new?slug=kk", nil)
	if status != 409 {
		t.Fatalf("duplicate status %d", status)
	}
}
