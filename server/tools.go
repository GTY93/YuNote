package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// backupReport is printed by -backup and -verify-backup and stored as
// report.json inside every backup archive. The maintenance scripts compare its
// fields against manifest.txt, so the field names are part of the archive
// format and must stay stable.
type backupReport struct {
	OK               bool   `json:"ok"`
	File             string `json:"file,omitempty"`
	Size             int64  `json:"size,omitempty"`
	Notes            int    `json:"notes"`
	SchemaVersion    string `json:"schemaVersion,omitempty"`
	Integrity        string `json:"integrity,omitempty"`
	SampleNoteID     int64  `json:"sampleNoteId"`
	SampleNoteSHA256 string `json:"sampleNoteSha256"`
	Error            string `json:"error,omitempty"`
}

func printReport(r backupReport) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(r)
}

func runBackup(dest string) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open database:", err)
		return 1
	}
	defer store.Close()
	abs, err := filepath.Abs(dest)
	if err != nil {
		abs = dest
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := store.BackupTo(ctx, abs); err != nil {
		printReport(backupReport{OK: false, File: abs, Error: err.Error()})
		return 1
	}
	rep := verifyBackupFile(abs)
	printReport(rep)
	if !rep.OK {
		return 1
	}
	return 0
}

func runVerifyBackup(file string) int {
	rep := verifyBackupFile(file)
	printReport(rep)
	if !rep.OK {
		return 1
	}
	return 0
}

// sampleNoteDigest hashes the newest live note so a restore can prove that the
// restored rows are byte-identical to the ones captured in the backup. Only a
// digest leaves the process; the body itself is never printed.
func sampleNoteDigest(db *sql.DB) (int64, string, error) {
	var id int64
	var body string
	err := db.QueryRow(`SELECT id, body FROM notes WHERE deleted_at IS NULL ORDER BY id DESC LIMIT 1`).Scan(&id, &body)
	if err == sql.ErrNoRows {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	h.Write([]byte("yunote-sample-v1\n"))
	fmt.Fprintf(h, "%d\n", id)
	h.Write([]byte(body))
	return id, hex.EncodeToString(h.Sum(nil)), nil
}

func verifyBackupFile(file string) backupReport {
	rep := backupReport{File: file}
	info, err := os.Stat(file)
	if err != nil {
		rep.Error = "无法读取备份文件: " + err.Error()
		return rep
	}
	rep.Size = info.Size()
	if info.Size() == 0 {
		rep.Error = "备份文件为空"
		return rep
	}
	if !info.Mode().IsRegular() {
		rep.Error = "备份不是普通文件"
		return rep
	}

	abs, err := filepath.Abs(file)
	if err != nil {
		abs = file
	}
	// A plain snapshot has no WAL and is opened immutable (zero writes).
	// A live data directory or a safety copy may still carry a -wal file, so
	// it is opened normally and SQLite replays the log. This only touches the
	// given file (or an isolated copy of the safety archive), never a
	// different database.
	hasWAL := false
	if walInfo, err := os.Stat(abs + "-wal"); err == nil && walInfo.Size() > 0 {
		hasWAL = true
	}
	dsn := sqliteDSN(abs, true)
	if hasWAL {
		dsn = sqliteDSN(abs, false)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		rep.Error = "无法打开备份: " + err.Error()
		return rep
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		rep.Error = "完整性检查失败: " + err.Error()
		return rep
	}
	rep.Integrity = integrity
	if integrity != "ok" {
		rep.Error = "数据库完整性检查未通过"
		return rep
	}
	for _, table := range []string{"notes", "sessions", "meta"} {
		var name string
		err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			rep.Error = "备份缺少数据表: " + table
			return rep
		}
	}
	if err := db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&rep.SchemaVersion); err != nil {
		rep.Error = "备份缺少 schema_version"
		return rep
	}
	if rep.SchemaVersion != fmt.Sprint(schemaVersion) {
		rep.Error = "备份 schema 版本不兼容: " + rep.SchemaVersion
		return rep
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM notes WHERE deleted_at IS NULL`).Scan(&rep.Notes); err != nil {
		rep.Error = "无法统计便签数量: " + err.Error()
		return rep
	}
	id, digest, err := sampleNoteDigest(db)
	if err != nil {
		rep.Error = "无法读取样本便签: " + err.Error()
		return rep
	}
	rep.SampleNoteID = id
	rep.SampleNoteSHA256 = digest
	rep.OK = true
	return rep
}
