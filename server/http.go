package main

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	cookieCID    = "yn_cid"
	cookieOwner  = "yn_owner"
	cookieUnlock = "yn_sid"
	cookieCSRF   = "yn_csrf"

	csrfHeader = "X-YN-CSRF"
)

type Server struct {
	cfg     Config
	store   *Store
	secret  []byte
	limiter *Limiter
	static  fs.FS
	index   []byte
	now     func() time.Time
}

func NewServer(cfg Config, store *Store, secret []byte, static fs.FS) (*Server, error) {
	index, err := fs.ReadFile(static, "index.html")
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg:     cfg,
		store:   store,
		secret:  secret,
		limiter: NewLimiter(),
		static:  static,
		index:   index,
		now:     time.Now,
	}, nil
}

type apiError struct {
	status int
	code   string
	msg    string
}

func (e *apiError) Error() string { return e.code + ": " + e.msg }

func errf(status int, code, msg string) *apiError {
	return &apiError{status: status, code: code, msg: msg}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, err *apiError) {
	writeJSON(w, err.status, map[string]any{"error": err.code, "message": err.msg})
}

func writeRateLimited(w http.ResponseWriter, wait time.Duration) {
	secs := int(wait.Seconds()) + 1
	w.Header().Set("Retry-After", itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":      "rate_limited",
		"message":    "操作过于频繁，请稍后再试",
		"retryAfter": secs,
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// --- middleware -------------------------------------------------------------

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self'; connect-src 'self'; font-src 'self'; object-src 'none'; "+
				"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/api/") || !strings.HasPrefix(r.URL.Path, "/assets/") {
			h.Set("Cache-Control", "no-store, max-age=0")
			h.Set("Pragma", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// redactPath hides note slugs and query strings from access logs.
func redactPath(p string) string {
	switch {
	case p == "/api/health" || p == "/api/config" || p == "/api/notes":
		return p
	case strings.HasPrefix(p, "/api/notes/"):
		return "/api/notes/:note"
	case strings.HasPrefix(p, "/assets/"):
		return p
	case p == "/":
		return "/"
	default:
		if isNotePath(p) {
			return "/:note"
		}
		return p
	}
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		log.Printf("%s %s %d %dB %s %s", r.Method, redactPath(r.URL.Path), sw.status, sw.bytes,
			time.Since(start).Round(time.Millisecond), s.clientIP(r))
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	handler := s.withLogging(s.withSecurityHeaders(http.HandlerFunc(s.route)))
	handler.ServeHTTP(w, r)
}

func isNotePath(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	rest := p[1:]
	if rest == "" || strings.Contains(rest, "/") {
		return false
	}
	return validSlug(rest)
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case p == "/":
		s.handleRoot(w, r)
	case strings.HasPrefix(p, "/api/"):
		s.handleAPI(w, r)
	case strings.HasPrefix(p, "/assets/"):
		s.serveAsset(w, r, p)
	case isNotePath(p):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.serveIndex(w, r)
	default:
		s.servePublicFile(w, r, p)
	}
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(s.index)
	}
}

var publicFiles = map[string]string{
	"/favicon.ico":          "image/x-icon",
	"/favicon-32.png":       "image/png",
	"/apple-touch-icon.png": "image/png",
	"/icon-192.png":         "image/png",
	"/icon-512.png":         "image/png",
	"/theme-init.js":        "text/javascript; charset=utf-8",
	"/manifest.webmanifest": "application/manifest+json; charset=utf-8",
	"/robots.txt":           "text/plain; charset=utf-8",
}

func (s *Server) servePublicFile(w http.ResponseWriter, r *http.Request, p string) {
	ctype, ok := publicFiles[p]
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.static, strings.TrimPrefix(p, "/"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, p string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	clean := path.Clean(p)
	if strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.static, strings.TrimPrefix(clean, "/"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(clean))
	if ctype == "" {
		ctype = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// --- request helpers --------------------------------------------------------

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if !s.isTrustedProxy(ip) {
		return ip.String()
	}
	// Walk X-Forwarded-For from the right, skipping our own trusted hops.
	xff := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(xff) - 1; i >= 0; i-- {
		cand := net.ParseIP(strings.TrimSpace(xff[i]))
		if cand == nil {
			break
		}
		if !s.isTrustedProxy(cand) {
			return cand.String()
		}
	}
	return ip.String()
}

func (s *Server) isTrustedProxy(ip net.IP) bool {
	for _, n := range s.cfg.TrustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Server) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if s.isTrustedProxy(net.ParseIP(s.clientIP(r))) {
		if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			return true
		}
	}
	return strings.HasPrefix(s.cfg.PublicOrigin, "https://")
}

func (s *Server) secureCookies(r *http.Request) bool {
	switch s.cfg.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	}
	return s.requestIsHTTPS(r)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: httpOnly,
		Secure:   s.secureCookies(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request, name string, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: httpOnly,
		Secure:   s.secureCookies(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

func validHexToken(v string, n int) bool {
	if len(v) != n*2 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ensureCSRF issues the double-submit token cookie if the browser lacks one.
func (s *Server) ensureCSRF(w http.ResponseWriter, r *http.Request) string {
	if v := cookieValue(r, cookieCSRF); validHexToken(v, 16) {
		return v
	}
	tok, err := randomHex(16)
	if err != nil {
		return ""
	}
	s.setCookie(w, r, cookieCSRF, tok, int(s.cfg.SessionTTL.Seconds()), false)
	return tok
}

func (s *Server) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	if origin == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if s.cfg.PublicOrigin != "" {
		pu, err := url.Parse(s.cfg.PublicOrigin)
		if err == nil && pu.Host != "" {
			if strings.EqualFold(u.Host, pu.Host) {
				return true
			}
		}
	}
	return strings.EqualFold(u.Host, r.Host)
}

// checkCSRF enforces same-origin and the double-submit token for writes.
func (s *Server) checkCSRF(r *http.Request) *apiError {
	if !s.sameOrigin(r) {
		return errf(http.StatusForbidden, "bad_origin", "请求来源校验失败")
	}
	cookie := cookieValue(r, cookieCSRF)
	header := r.Header.Get(csrfHeader)
	if !validHexToken(cookie, 16) || header == "" || header != cookie {
		return errf(http.StatusForbidden, "bad_csrf", "会话校验失败，请刷新页面后重试")
	}
	return nil
}

const maxJSONOverhead = 1 << 20

func decodeJSONBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) *apiError {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes*6+maxJSONOverhead)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errf(http.StatusRequestEntityTooLarge, "too_large", "内容超过大小限制")
		}
		if errors.Is(err, io.EOF) {
			return errf(http.StatusBadRequest, "bad_request", "请求内容为空")
		}
		return errf(http.StatusBadRequest, "bad_request", "请求格式错误")
	}
	return nil
}
