package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const Version = "1.0.0-alpha.1"

// Config is the whole site configuration; everything is driven by environment
// variables so the container stays stateless apart from its data volume.
type Config struct {
	Addr               string
	DataDir            string
	DBPath             string
	SecretKeyPath      string
	AllowCreate        bool
	MaxBodyBytes       int64
	SessionTTL         time.Duration
	OwnerTTL           time.Duration
	TicketTTL          time.Duration
	NoteTTL            time.Duration // 0 means notes never expire
	TrustedProxies     []*net.IPNet
	PublicOrigin       string
	CookieSecure       string // "auto" | "true" | "false"
	RateCreatePerMin   int
	RateWritePerMin    int
	RateUnlockPer15Min int
	RateUnlockIPPer15  int
	RateRecoverPer15   int
	ArgonMemoryKiB     uint32
	ArgonTime          uint32
	ArgonThreads       uint8
	StaticDir          string // dev-only override; empty means embedded assets
}

func envStr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return n, nil
}

func envBool(key string, def bool) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("%s must be a boolean", key)
}

func loadConfig() (Config, error) {
	cfg := Config{
		Addr:         envStr("YN_ADDR", "0.0.0.0:8098"),
		DataDir:      envStr("YN_DATA_DIR", "./data"),
		PublicOrigin: strings.TrimRight(envStr("YN_PUBLIC_ORIGIN", ""), "/"),
		CookieSecure: strings.ToLower(envStr("YN_COOKIE_SECURE", "auto")),
	}
	var err error
	if cfg.AllowCreate, err = envBool("YN_ALLOW_CREATE", true); err != nil {
		return cfg, err
	}
	maxBytes, err := envInt("YN_MAX_BODY_BYTES", 1<<20)
	if err != nil {
		return cfg, err
	}
	if maxBytes < 1024 {
		return cfg, errors.New("YN_MAX_BODY_BYTES must be at least 1024")
	}
	cfg.MaxBodyBytes = int64(maxBytes)

	sessHours, err := envInt("YN_SESSION_TTL_HOURS", 12)
	if err != nil {
		return cfg, err
	}
	ownerDays, err := envInt("YN_OWNER_TTL_DAYS", 180)
	if err != nil {
		return cfg, err
	}
	ticketMin, err := envInt("YN_TICKET_TTL_MINUTES", 30)
	if err != nil {
		return cfg, err
	}
	noteDays, err := envInt("YN_NOTE_TTL_DAYS", 0)
	if err != nil {
		return cfg, err
	}
	cfg.SessionTTL = time.Duration(sessHours) * time.Hour
	cfg.OwnerTTL = time.Duration(ownerDays) * 24 * time.Hour
	cfg.TicketTTL = time.Duration(ticketMin) * time.Minute
	cfg.NoteTTL = time.Duration(noteDays) * 24 * time.Hour

	cfg.DBPath = envStr("YN_DB_PATH", filepath.Join(cfg.DataDir, "yunote.db"))
	cfg.SecretKeyPath = envStr("YN_SECRET_KEY_FILE", filepath.Join(cfg.DataDir, "session.key"))

	if cfg.RateCreatePerMin, err = envInt("YN_RATE_CREATE_PER_MIN", 30); err != nil {
		return cfg, err
	}
	if cfg.RateWritePerMin, err = envInt("YN_RATE_WRITE_PER_MIN", 600); err != nil {
		return cfg, err
	}
	if cfg.RateUnlockPer15Min, err = envInt("YN_RATE_UNLOCK_PER_15MIN", 12); err != nil {
		return cfg, err
	}
	if cfg.RateUnlockIPPer15, err = envInt("YN_RATE_UNLOCK_IP_PER_15MIN", 60); err != nil {
		return cfg, err
	}
	if cfg.RateRecoverPer15, err = envInt("YN_RATE_RECOVER_PER_15MIN", 8); err != nil {
		return cfg, err
	}
	if cfg.RateCreatePerMin <= 0 || cfg.RateWritePerMin <= 0 || cfg.RateUnlockPer15Min <= 0 {
		return cfg, errors.New("rate limits must be positive")
	}

	cfg.ArgonMemoryKiB = 64 * 1024
	cfg.ArgonTime = 2
	cfg.ArgonThreads = 2
	cfg.StaticDir = envStr("YN_STATIC_DIR", "")

	proxies := envStr("YN_TRUSTED_PROXIES", "")
	for _, item := range strings.Split(proxies, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		_, network, err := net.ParseCIDR(item)
		if err != nil {
			return cfg, fmt.Errorf("invalid YN_TRUSTED_PROXIES entry %q: %w", item, err)
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, network)
	}
	if cfg.CookieSecure != "auto" && cfg.CookieSecure != "true" && cfg.CookieSecure != "false" {
		return cfg, errors.New("YN_COOKIE_SECURE must be auto, true or false")
	}
	return cfg, nil
}

// loadOrCreateSecret reads the persistent HMAC key, generating it exactly once.
// Existing keys are never overwritten so tickets stay valid across restarts.
func loadOrCreateSecret(path string) ([]byte, error) {
	if data, err := os.ReadFile(path); err == nil {
		key, err := hex.DecodeString(strings.TrimSpace(string(data)))
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("secret key %s is malformed", path)
		}
		return key, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	return key, f.Close()
}
