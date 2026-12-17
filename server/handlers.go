package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

type notePayload struct {
	Slug      string  `json:"slug"`
	LockMode  string  `json:"lockMode"`
	Locked    bool    `json:"locked"`
	IsOwner   bool    `json:"isOwner"`
	CanEdit   bool    `json:"canEdit"`
	Unlocked  bool    `json:"unlocked"`
	Body      *string `json:"body,omitempty"`
	Revision  *int64  `json:"revision,omitempty"`
	UpdatedAt *int64  `json:"updatedAt,omitempty"`
	ExpiresAt *int64  `json:"expiresAt,omitempty"`
}

func buildPayload(n *Note, owner, unlocked bool) notePayload {
	p := notePayload{
		Slug:     n.Slug,
		LockMode: n.LockMode,
		IsOwner:  owner,
		Unlocked: unlocked,
	}
	if n.LockMode == "view" && !unlocked {
		p.Locked = true
		return p
	}
	body := n.Body
	rev := n.Revision
	upd := n.UpdatedAt
	p.Body = &body
	p.Revision = &rev
	p.UpdatedAt = &upd
	if n.ExpiresAt.Valid {
		e := n.ExpiresAt.Int64
		p.ExpiresAt = &e
	}
	p.CanEdit = n.LockMode == "none" || unlocked
	return p
}

func (s *Server) isOwner(ctx context.Context, q queryer, r *http.Request, note *Note, now int64) bool {
	if note.OwnerHash == "" {
		return false
	}
	tok := cookieValue(r, cookieOwner)
	if tok == "" {
		return false
	}
	h := sha256Hex(tok)
	if subtle.ConstantTimeCompare([]byte(h), []byte(note.OwnerHash)) != 1 {
		return false
	}
	sess, err := getSession(ctx, q, h, now)
	if err != nil || sess == nil {
		return false
	}
	return sess.NoteID == note.ID && sess.Role == "owner"
}

func (s *Server) isUnlocked(ctx context.Context, q queryer, r *http.Request, note *Note, now int64) bool {
	tok := cookieValue(r, cookieUnlock)
	if tok == "" {
		return false
	}
	sess, err := getSession(ctx, q, sha256Hex(tok), now)
	if err != nil || sess == nil {
		return false
	}
	return sess.NoteID == note.ID && sess.Role == "unlock"
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, errf(http.StatusMethodNotAllowed, "method_not_allowed", "不支持的请求方法"))
}

// issueTicket allocates a fresh slug and a signed creation ticket bound to
// the browser's cid cookie. It never touches the notes table.
func (s *Server) issueTicket(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("create:"+ip, s.cfg.RateCreatePerMin, time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return "", "", false
	}
	cid := cookieValue(r, cookieCID)
	if !validHexToken(cid, 16) {
		fresh, err := randomHex(16)
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return "", "", false
		}
		cid = fresh
		s.setCookie(w, r, cookieCID, cid, 365*24*3600, true)
	}
	slug := ""
	if r.Method == http.MethodPost && r.URL.Path == "/api/new" && r.URL.Query().Has("slug") {
		if e := s.checkCSRF(r); e != nil {
			writeError(w, e)
			return "", "", false
		}
		slug = r.URL.Query().Get("slug")
		if !validSlug(slug) {
			writeError(w, errf(http.StatusBadRequest, "bad_slug", "地址请用 2 至 32 位小写字母或数字，api 为保留字"))
			return "", "", false
		}
		exists, err := s.store.slugExists(r.Context(), slug)
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return "", "", false
		}
		if exists {
			writeError(w, errf(http.StatusConflict, "slug_taken", "该地址已使用或已停用"))
			return "", "", false
		}
	}
	for i := 0; slug == "" && i < 6; i++ {
		cand, err := generateSlug()
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return "", "", false
		}
		exists, err := s.store.slugExists(r.Context(), cand)
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return "", "", false
		}
		if !exists {
			slug = cand
			break
		}
	}
	if slug == "" {
		writeError(w, errf(http.StatusServiceUnavailable, "unavailable", "暂时无法分配新地址，请稍后再试"))
		return "", "", false
	}
	ticket := signTicket(s.secret, slug, cid, now+int64(s.cfg.TicketTTL.Seconds()))
	return slug, ticket, true
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	if !s.cfg.AllowCreate {
		s.serveIndex(w, r)
		return
	}
	slug, ticket, ok := s.issueTicket(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	http.Redirect(w, r, "/"+slug+"#new="+ticket, http.StatusFound)
}

func (s *Server) handleNewTicket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		methodNotAllowed(w, "GET, POST")
		return
	}
	if !s.cfg.AllowCreate {
		writeError(w, errf(http.StatusForbidden, "create_disabled", "本站暂未开放新建便签"))
		return
	}
	slug, ticket, ok := s.issueTicket(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slug": slug, "ticket": ticket})
}

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/api/")
	switch {
	case p == "health":
		s.handleHealth(w, r)
	case p == "config":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		s.ensureCSRF(w, r)
		writeJSON(w, http.StatusOK, map[string]any{
			"version":           Version,
			"allowCreate":       s.cfg.AllowCreate,
			"maxBytes":          s.cfg.MaxBodyBytes,
			"minPasswordLength": minPasswordRunes,
			"maxPasswordBytes":  maxPasswordBytes,
			"sessionTtlHours":   int(s.cfg.SessionTTL.Hours()),
			"ticketTtlMinutes":  int(s.cfg.TicketTTL.Minutes()),
		})
	case p == "new":
		s.handleNewTicket(w, r)
	case p == "notes":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.handleCreate(w, r)
	case strings.HasPrefix(p, "notes/"):
		rest := strings.TrimPrefix(p, "notes/")
		parts := strings.Split(rest, "/")
		slug := parts[0]
		if !validSlug(slug) {
			writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
			return
		}
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				s.handleGetNote(w, r, slug)
			case http.MethodPut:
				s.handleUpdate(w, r, slug)
			case http.MethodDelete:
				s.handleDelete(w, r, slug)
			default:
				methodNotAllowed(w, "GET, PUT, DELETE")
			}
			return
		}
		if len(parts) == 2 {
			switch parts[1] {
			case "unlock":
				if r.Method != http.MethodPost {
					methodNotAllowed(w, "POST")
					return
				}
				s.handleUnlock(w, r, slug)
			case "lock":
				if r.Method != http.MethodPost {
					methodNotAllowed(w, "POST")
					return
				}
				s.handleLock(w, r, slug)
			case "protection":
				if r.Method != http.MethodPut {
					methodNotAllowed(w, "PUT")
					return
				}
				s.handleProtection(w, r, slug)
			case "recover":
				if r.Method != http.MethodPost {
					methodNotAllowed(w, "POST")
					return
				}
				s.handleRecover(w, r, slug)
			default:
				writeError(w, errf(http.StatusNotFound, "not_found", "接口不存在"))
			}
			return
		}
		writeError(w, errf(http.StatusNotFound, "not_found", "接口不存在"))
	default:
		writeError(w, errf(http.StatusNotFound, "not_found", "接口不存在"))
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "error", "version": Version})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": Version})
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	note, err := getActiveNote(r.Context(), s.store.db, slug, now)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	if note == nil {
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
		return
	}
	s.ensureCSRF(w, r)
	owner := s.isOwner(r.Context(), s.store.db, r, note, now)
	unlocked := s.isUnlocked(r.Context(), s.store.db, r, note, now)
	writeJSON(w, http.StatusOK, buildPayload(note, owner, unlocked))
}

type createRequest struct {
	Slug     string `json:"slug"`
	Ticket   string `json:"ticket"`
	Body     string `json:"body"`
	LockMode string `json:"lockMode"`
	Password string `json:"password"`
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("create:"+ip, s.cfg.RateCreatePerMin, time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if !s.cfg.AllowCreate {
		writeError(w, errf(http.StatusForbidden, "create_disabled", "本站暂未开放新建便签"))
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req createRequest
	if e := decodeJSONBody(w, r, s.cfg.MaxBodyBytes, &req); e != nil {
		writeError(w, e)
		return
	}
	if !validSlug(req.Slug) {
		writeError(w, errf(http.StatusBadRequest, "bad_slug", "便签地址无效"))
		return
	}
	cid := cookieValue(r, cookieCID)
	if !validHexToken(cid, 16) || !verifyTicket(s.secret, req.Ticket, req.Slug, cid, now) {
		writeError(w, errf(http.StatusForbidden, "invalid_ticket", "创建凭据无效或已过期，请返回首页重新开始"))
		return
	}
	lockMode := req.LockMode
	if lockMode == "" {
		lockMode = "none"
	}
	if lockMode != "none" && lockMode != "edit" && lockMode != "view" {
		writeError(w, errf(http.StatusBadRequest, "bad_lock_mode", "保护模式无效"))
		return
	}
	if int64(len(req.Body)) > s.cfg.MaxBodyBytes {
		writeError(w, errf(http.StatusRequestEntityTooLarge, "too_large", "内容超过 1 MiB 上限"))
		return
	}
	if req.Body == "" && lockMode == "none" {
		writeError(w, errf(http.StatusBadRequest, "empty", "请先输入内容"))
		return
	}
	pwHash := ""
	if lockMode != "none" {
		if err := validatePassword(req.Password); err != nil {
			writeError(w, errf(http.StatusBadRequest, "weak_password", err.Error()))
			return
		}
		h, err := hashPassword(req.Password, s.cfg.ArgonMemoryKiB, s.cfg.ArgonTime, s.cfg.ArgonThreads)
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return
		}
		pwHash = h
	}
	ownerSecret, err := randomToken(32)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	ownerHash := sha256Hex(ownerSecret)
	recoveryCode := ""
	recoveryHash := ""
	if lockMode != "none" {
		code, err := generateRecoveryCode()
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return
		}
		recoveryCode = code
		recoveryHash = sha256Hex(normalizeRecoveryCode(code))
	}
	unlockSecret, err := randomToken(32)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	var expiresAt sql.NullInt64
	if s.cfg.NoteTTL > 0 {
		expiresAt = sql.NullInt64{Int64: now + int64(s.cfg.NoteTTL.Seconds()), Valid: true}
	}
	note := &Note{
		Slug:         req.Slug,
		Body:         req.Body,
		Revision:     1,
		LockMode:     lockMode,
		PWHash:       pwHash,
		OwnerHash:    ownerHash,
		RecoveryHash: recoveryHash,
		CreatedAt:    now,
		UpdatedAt:    now,
		ExpiresAt:    expiresAt,
	}
	err = s.store.withTx(func(tx *sql.Tx) error {
		exists, err := getActiveNote(r.Context(), tx, req.Slug, now)
		if err != nil {
			return err
		}
		if exists != nil {
			return errSlugExists
		}
		var any int
		err = tx.QueryRowContext(r.Context(), `SELECT 1 FROM notes WHERE slug = ?`, req.Slug).Scan(&any)
		if err == nil {
			return errSlugExists
		}
		if err != sql.ErrNoRows {
			return err
		}
		id, err := insertNoteTx(r.Context(), tx, note)
		if err != nil {
			return err
		}
		note.ID = id
		if err := insertSessionTx(r.Context(), tx, ownerHash, id, "owner", now, now+int64(s.cfg.OwnerTTL.Seconds())); err != nil {
			return err
		}
		if lockMode != "none" && unlockSecret != "" {
			// The creator just chose the password; keep this browser unlocked
			// instead of asking for it again on the first save.
			return insertSessionTx(r.Context(), tx, sha256Hex(unlockSecret), id, "unlock", now,
				now+int64(s.cfg.SessionTTL.Seconds()))
		}
		return nil
	})
	if err == errSlugExists {
		writeError(w, errf(http.StatusConflict, "slug_taken", "该地址已被占用，请重新新建"))
		return
	}
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "保存失败，请重试"))
		return
	}
	s.setCookie(w, r, cookieOwner, ownerSecret, int(s.cfg.OwnerTTL.Seconds()), true)
	if lockMode != "none" {
		s.setCookie(w, r, cookieUnlock, unlockSecret, int(s.cfg.SessionTTL.Seconds()), true)
	}
	s.ensureCSRF(w, r)
	resp := struct {
		notePayload
		RecoveryCode string `json:"recoveryCode,omitempty"`
	}{buildPayload(note, true, lockMode != "none"), recoveryCode}
	writeJSON(w, http.StatusCreated, resp)
}

type updateRequest struct {
	Body     *string `json:"body"`
	Revision *int64  `json:"revision"`
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("write:"+ip, s.cfg.RateWritePerMin, time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req updateRequest
	if e := decodeJSONBody(w, r, s.cfg.MaxBodyBytes, &req); e != nil {
		writeError(w, e)
		return
	}
	if req.Body == nil || req.Revision == nil {
		writeError(w, errf(http.StatusBadRequest, "bad_request", "缺少正文或版本号"))
		return
	}
	if int64(len(*req.Body)) > s.cfg.MaxBodyBytes {
		writeError(w, errf(http.StatusRequestEntityTooLarge, "too_large", "内容超过 1 MiB 上限，未保存"))
		return
	}
	var (
		conflict     bool
		curRev       int64
		curBody      string
		curUpdatedAt int64
		newRev       int64
		denied       bool
		notFound     bool
	)
	err := s.store.withTx(func(tx *sql.Tx) error {
		note, err := getActiveNote(r.Context(), tx, slug, now)
		if err != nil {
			return err
		}
		if note == nil {
			notFound = true
			return nil
		}
		unlocked := s.isUnlocked(r.Context(), tx, r, note, now)
		if note.LockMode != "none" && !unlocked {
			denied = true
			return nil
		}
		if *req.Revision != note.Revision {
			conflict = true
			curRev = note.Revision
			curBody = note.Body
			curUpdatedAt = note.UpdatedAt
			return nil
		}
		newRev = note.Revision + 1
		res, err := tx.ExecContext(r.Context(),
			`UPDATE notes SET body = ?, revision = ?, updated_at = ? WHERE id = ? AND revision = ? AND deleted_at IS NULL`,
			*req.Body, newRev, now, note.ID, note.Revision)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			conflict = true
			curRev = note.Revision
			curBody = note.Body
			curUpdatedAt = note.UpdatedAt
			return nil
		}
		return nil
	})
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "保存失败，请重试"))
		return
	}
	switch {
	case notFound:
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
	case denied:
		writeError(w, errf(http.StatusForbidden, "locked", "便签已加锁，请先解锁后再编辑"))
	case conflict:
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "conflict",
			"message":   "便签已在其他设备更新",
			"revision":  curRev,
			"body":      curBody,
			"updatedAt": curUpdatedAt,
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"slug":      slug,
			"revision":  newRev,
			"updatedAt": now,
			"saved":     true,
		})
	}
}

func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("unlock:"+ip+":"+slug, s.cfg.RateUnlockPer15Min, 15*time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if ok, wait := s.limiter.Allow("unlock-ip:"+ip, s.cfg.RateUnlockIPPer15, 15*time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if e := decodeJSONBody(w, r, 4096, &req); e != nil {
		writeError(w, e)
		return
	}
	note, err := getActiveNote(r.Context(), s.store.db, slug, now)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	if note == nil {
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
		return
	}
	owner := s.isOwner(r.Context(), s.store.db, r, note, now)
	if note.LockMode == "none" {
		writeJSON(w, http.StatusOK, buildPayload(note, owner, false))
		return
	}
	if !verifyPassword(req.Password, note.PWHash) {
		writeError(w, errf(http.StatusUnauthorized, "bad_password", "密码不正确"))
		return
	}
	secret, err := randomToken(32)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	hash := sha256Hex(secret)
	exp := now + int64(s.cfg.SessionTTL.Seconds())
	err = s.store.withTx(func(tx *sql.Tx) error {
		if err := deleteExpiredSessionsTx(r.Context(), tx, now); err != nil {
			return err
		}
		return insertSessionTx(r.Context(), tx, hash, note.ID, "unlock", now, exp)
	})
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	s.setCookie(w, r, cookieUnlock, secret, int(s.cfg.SessionTTL.Seconds()), true)
	writeJSON(w, http.StatusOK, buildPayload(note, owner, true))
}

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request, slug string) {
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	if tok := cookieValue(r, cookieUnlock); tok != "" {
		_ = deleteSession(r.Context(), s.store.db, sha256Hex(tok))
		s.clearCookie(w, r, cookieUnlock, true)
	}
	writeJSON(w, http.StatusOK, map[string]any{"locked": true})
}

func (s *Server) handleProtection(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("write:"+ip, s.cfg.RateWritePerMin, time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		LockMode        string `json:"lockMode"`
		NewPassword     string `json:"newPassword"`
	}
	if e := decodeJSONBody(w, r, 4096, &req); e != nil {
		writeError(w, e)
		return
	}
	if req.LockMode != "none" && req.LockMode != "edit" && req.LockMode != "view" {
		writeError(w, errf(http.StatusBadRequest, "bad_lock_mode", "保护模式无效"))
		return
	}
	newHash := ""
	if req.LockMode != "none" && req.NewPassword != "" {
		if err := validatePassword(req.NewPassword); err != nil {
			writeError(w, errf(http.StatusBadRequest, "weak_password", err.Error()))
			return
		}
		h, err := hashPassword(req.NewPassword, s.cfg.ArgonMemoryKiB, s.cfg.ArgonTime, s.cfg.ArgonThreads)
		if err != nil {
			writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
			return
		}
		newHash = h
	}
	var (
		forbidden    bool
		badPassword  bool
		needPassword bool
		notFound     bool
		recoveryCode string
		unlockSecret string
	)
	unlockSecret, _ = randomToken(32)
	err := s.store.withTx(func(tx *sql.Tx) error {
		note, err := getActiveNote(r.Context(), tx, slug, now)
		if err != nil {
			return err
		}
		if note == nil {
			notFound = true
			return nil
		}
		if !s.isOwner(r.Context(), tx, r, note, now) {
			forbidden = true
			return nil
		}
		if note.LockMode != "none" && !verifyPassword(req.CurrentPassword, note.PWHash) {
			badPassword = true
			return nil
		}
		pwHash := note.PWHash
		recoveryHash := note.RecoveryHash
		if req.LockMode == "none" {
			pwHash = ""
			recoveryHash = ""
		} else {
			if newHash != "" {
				pwHash = newHash
			}
			if pwHash == "" {
				needPassword = true
				return nil
			}
			if recoveryHash == "" {
				code, err := generateRecoveryCode()
				if err != nil {
					return err
				}
				recoveryCode = code
				recoveryHash = sha256Hex(normalizeRecoveryCode(code))
			}
		}
		if _, err := tx.ExecContext(r.Context(),
			`UPDATE notes SET lock_mode = ?, pw_hash = ?, recovery_hash = ?, updated_at = ? WHERE id = ?`,
			req.LockMode, pwHash, recoveryHash, now, note.ID); err != nil {
			return err
		}
		// Any protection change invalidates every existing unlock session.
		if err := deleteUnlockSessionsTx(r.Context(), tx, note.ID); err != nil {
			return err
		}
		if req.LockMode != "none" && unlockSecret != "" {
			// The owner just proved knowledge of the password, keep this
			// browser unlocked instead of forcing an immediate re-entry.
			return insertSessionTx(r.Context(), tx, sha256Hex(unlockSecret), note.ID, "unlock", now,
				now+int64(s.cfg.SessionTTL.Seconds()))
		}
		return nil
	})
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "保存失败，请重试"))
		return
	}
	switch {
	case notFound:
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
	case forbidden:
		writeError(w, errf(http.StatusForbidden, "forbidden", "仅创建者可修改保护设置"))
	case badPassword:
		writeError(w, errf(http.StatusForbidden, "bad_password", "当前密码不正确"))
	case needPassword:
		writeError(w, errf(http.StatusBadRequest, "weak_password", errPasswordTooShort.Error()))
	default:
		if req.LockMode != "none" && unlockSecret != "" {
			s.setCookie(w, r, cookieUnlock, unlockSecret, int(s.cfg.SessionTTL.Seconds()), true)
		} else {
			s.clearCookie(w, r, cookieUnlock, true)
		}
		resp := map[string]any{"lockMode": req.LockMode}
		if recoveryCode != "" {
			resp["recoveryCode"] = recoveryCode
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func (s *Server) handleRecover(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("recover:"+ip+":"+slug, s.cfg.RateRecoverPer15, 15*time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req struct {
		RecoveryCode string `json:"recoveryCode"`
	}
	if e := decodeJSONBody(w, r, 4096, &req); e != nil {
		writeError(w, e)
		return
	}
	note, err := getActiveNote(r.Context(), s.store.db, slug, now)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	if note == nil {
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
		return
	}
	if note.RecoveryHash == "" {
		writeError(w, errf(http.StatusBadRequest, "no_recovery", "此便签尚未设置恢复码"))
		return
	}
	if subtle.ConstantTimeCompare([]byte(sha256Hex(normalizeRecoveryCode(req.RecoveryCode))), []byte(note.RecoveryHash)) != 1 {
		writeError(w, errf(http.StatusForbidden, "bad_recovery", "恢复码不正确"))
		return
	}
	newCode, err := generateRecoveryCode()
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	ownerSecret, err := randomToken(32)
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	ownerHash := sha256Hex(ownerSecret)
	err = s.store.withTx(func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(),
			`UPDATE notes SET owner_hash = ?, recovery_hash = ?, updated_at = ? WHERE id = ?`,
			ownerHash, sha256Hex(normalizeRecoveryCode(newCode)), now, note.ID); err != nil {
			return err
		}
		if err := deleteAllSessionsTx(r.Context(), tx, note.ID); err != nil {
			return err
		}
		return insertSessionTx(r.Context(), tx, ownerHash, note.ID, "owner", now, now+int64(s.cfg.OwnerTTL.Seconds()))
	})
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "服务暂时不可用"))
		return
	}
	s.setCookie(w, r, cookieOwner, ownerSecret, int(s.cfg.OwnerTTL.Seconds()), true)
	s.clearCookie(w, r, cookieUnlock, true)
	writeJSON(w, http.StatusOK, map[string]any{
		"isOwner":      true,
		"recoveryCode": newCode,
		"lockMode":     note.LockMode,
	})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, slug string) {
	now := s.now().Unix()
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow("write:"+ip, s.cfg.RateWritePerMin, time.Minute, s.now()); !ok {
		writeRateLimited(w, wait)
		return
	}
	if e := s.checkCSRF(r); e != nil {
		writeError(w, e)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if e := decodeJSONBody(w, r, 4096, &req); e != nil {
		writeError(w, e)
		return
	}
	var forbidden, badPassword, notFound bool
	err := s.store.withTx(func(tx *sql.Tx) error {
		note, err := getActiveNote(r.Context(), tx, slug, now)
		if err != nil {
			return err
		}
		if note == nil {
			notFound = true
			return nil
		}
		if !s.isOwner(r.Context(), tx, r, note, now) {
			forbidden = true
			return nil
		}
		if note.LockMode != "none" && !verifyPassword(req.Password, note.PWHash) {
			badPassword = true
			return nil
		}
		if _, err := tx.ExecContext(r.Context(),
			`UPDATE notes SET deleted_at = ?, body = '', updated_at = ? WHERE id = ?`, now, now, note.ID); err != nil {
			return err
		}
		return deleteAllSessionsTx(r.Context(), tx, note.ID)
	})
	if err != nil {
		writeError(w, errf(http.StatusInternalServerError, "internal", "删除失败，请重试"))
		return
	}
	switch {
	case notFound:
		writeError(w, errf(http.StatusNotFound, "not_found", "便签不存在或已删除"))
	case forbidden:
		writeError(w, errf(http.StatusForbidden, "forbidden", "仅创建者可删除便签"))
	case badPassword:
		writeError(w, errf(http.StatusForbidden, "bad_password", "请输入当前密码"))
	default:
		s.clearCookie(w, r, cookieOwner, true)
		s.clearCookie(w, r, cookieUnlock, true)
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
	}
}
