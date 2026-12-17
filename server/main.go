package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	var (
		showVersion  = flag.Bool("version", false, "print version and exit")
		healthcheck  = flag.Bool("healthcheck", false, "probe the local /api/health endpoint and exit")
		healthURL    = flag.String("health-url", "", "override healthcheck URL")
		backupDest   = flag.String("backup", "", "write a consistent SQLite snapshot to this path and exit")
		verifyBackup = flag.String("verify-backup", "", "verify a snapshot file and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println(Version)
		return
	}
	if *healthcheck {
		os.Exit(runHealthcheck(*healthURL))
	}
	if *backupDest != "" {
		os.Exit(runBackup(*backupDest))
	}
	if *verifyBackup != "" {
		os.Exit(runVerifyBackup(*verifyBackup))
	}
	if err := runServer(); err != nil {
		log.Printf("fatal: %v", err)
		os.Exit(1)
	}
}

func runServer() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()

	secret, err := loadOrCreateSecret(cfg.SecretKeyPath)
	if err != nil {
		return fmt.Errorf("session key: %w", err)
	}

	var static fs.FS
	if cfg.StaticDir != "" {
		static = os.DirFS(cfg.StaticDir)
	} else {
		static, err = embeddedStatic()
		if err != nil {
			return fmt.Errorf("embedded assets: %w", err)
		}
	}
	srv, err := NewServer(cfg, store, secret, static)
	if err != nil {
		return err
	}

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          log.New(os.Stderr, "http: ", log.LstdFlags),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = store.deleteExpiredSessions(context.Background(), nowUnix())
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("YuNote %s listening on %s (allow_create=%v, data=%s)", Version, cfg.Addr, cfg.AllowCreate, cfg.DataDir)
		errCh <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		log.Printf("shutting down")
		return httpSrv.Shutdown(shutdownCtx)
	}
}

func runHealthcheck(override string) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	target := override
	if target == "" {
		addr := cfg.Addr
		host, port := splitHostPort(addr)
		if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
			host = "127.0.0.1"
		}
		target = "http://" + host + ":" + port + "/api/health"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: invalid response")
		return 1
	}
	if resp.StatusCode != http.StatusOK || body.Status != "ok" {
		fmt.Fprintf(os.Stderr, "healthcheck: status=%d body=%+v\n", resp.StatusCode, body)
		return 1
	}
	fmt.Printf("ok %s\n", body.Version)
	return 0
}

func splitHostPort(addr string) (string, string) {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[:i], addr[i+1:]
		}
	}
	return "", "8098"
}
