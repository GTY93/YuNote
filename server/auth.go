package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	minPasswordRunes = 8
	maxPasswordBytes = 256
	slugLength       = 12
	slugAlphabet     = "abcdefghjkmnpqrstuvwxyz23456789" // 31 unambiguous lowercase chars
	recoveryAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

var (
	errPasswordTooShort = fmt.Errorf("密码至少需要 %d 位", minPasswordRunes)
	errPasswordTooLong  = fmt.Errorf("密码过长（最多 %d 字节）", maxPasswordBytes)
)

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// randomToken returns a URL-safe secret with n bytes of entropy.
func randomToken(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// generateSlug creates a 12 character slug from a cryptographic source.
func generateSlug() (string, error) {
	out := make([]byte, 0, slugLength)
	buf := make([]byte, slugLength*2)
	for len(out) < slugLength {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			// Rejection sampling removes modulo bias (256 % 31 != 0).
			if int(b) >= 248 {
				continue
			}
			out = append(out, slugAlphabet[int(b)%len(slugAlphabet)])
			if len(out) == slugLength {
				break
			}
		}
	}
	return string(out), nil
}

// validSlug accepts the alphabet used for generated slugs.
func validSlug(s string) bool {
	if s == "api" || len(s) < 2 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func validatePassword(pw string) error {
	if !utf8.ValidString(pw) {
		return errors.New("密码编码无效")
	}
	if utf8.RuneCountInString(pw) < minPasswordRunes {
		return errPasswordTooShort
	}
	if len(pw) > maxPasswordBytes {
		return errPasswordTooLong
	}
	return nil
}

// hashPassword derives an Argon2id hash with a fresh 16 byte salt. The encoded
// string carries its own parameters and version so future parameter bumps stay
// backwards compatible with existing hashes.
func hashPassword(pw string, memoryKiB uint32, timeCost uint32, threads uint8) (string, error) {
	salt, err := randomBytes(16)
	if err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, timeCost, memoryKiB, threads, 32)
	return fmt.Sprintf("argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memoryKiB, timeCost, threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[1], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	if memory == 0 || memory > 1024*1024 || timeCost == 0 || timeCost > 10 || threads == 0 || threads > 16 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// --- creation tickets -------------------------------------------------------

// ticketPayload is "v1|slug|cidHash|expUnix" signed with the server secret.
func signTicket(secret []byte, slug, cid string, exp int64) string {
	payload := "v1|" + slug + "|" + sha256Hex(cid) + "|" + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("ticket|" + payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + hex.EncodeToString(mac.Sum(nil))))
}

func verifyTicket(secret []byte, token, slug, cid string, now int64) bool {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 5 || parts[0] != "v1" {
		return false
	}
	if parts[1] != slug || parts[2] != sha256Hex(cid) {
		return false
	}
	exp, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || exp < now {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("ticket|" + strings.Join(parts[:4], "|")))
	want := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(parts[4]), []byte(want))
}

// --- recovery codes ---------------------------------------------------------

func generateRecoveryCode() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var b strings.Builder
	for i, v := range buf {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
	}
	return b.String(), nil
}

func normalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			switch r {
			case 'O':
				r = '0'
			case 'I', 'L':
				r = '1'
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
