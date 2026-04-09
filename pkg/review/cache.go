package review

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Cache struct {
	baseDir string
	db      *sql.DB
}

func NewCache(baseDir string) (*Cache, error) {
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create review cache dir: %w", err)
	}
	dbPath := filepath.Join(baseDir, "cache.db")
	db, err := sql.Open("sqlite", dbPath+"?_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open review cache db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode = MEMORY`); err != nil {
		db.Close()
		return nil, fmt.Errorf("configure review cache db journal: %w", err)
	}
	if _, err := db.Exec(`PRAGMA synchronous = OFF`); err != nil {
		db.Close()
		return nil, fmt.Errorf("configure review cache db: %w", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS cache_entries (
			cache_key TEXT PRIMARY KEY,
			payload   BLOB NOT NULL,
			updated_at TEXT NOT NULL
		)
	`); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate review cache db: %w", err)
	}
	return &Cache{baseDir: baseDir, db: db}, nil
}

func (c *Cache) LoadJSON(rel string, v any) (bool, error) {
	data, ok, err := c.LoadBytes(rel)
	if err != nil || !ok {
		return ok, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("decode cache value %s: %w", rel, err)
	}
	return true, nil
}

func (c *Cache) SaveJSON(rel string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal cache value %s: %w", rel, err)
	}
	return c.SaveBytes(rel, data)
}

func (c *Cache) LoadBytes(rel string) ([]byte, bool, error) {
	if c == nil || c.db == nil {
		return nil, false, fmt.Errorf("review cache is not available")
	}
	var data []byte
	err := c.db.QueryRow(`SELECT payload FROM cache_entries WHERE cache_key = ?`, rel).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read cache entry %s: %w", rel, err)
	}
	return data, true, nil
}

func (c *Cache) SaveBytes(rel string, data []byte) error {
	if c == nil || c.db == nil {
		return fmt.Errorf("review cache is not available")
	}
	_, err := c.db.Exec(`
		INSERT INTO cache_entries (cache_key, payload, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET
			payload = excluded.payload,
			updated_at = excluded.updated_at
	`, rel, data, time.Now().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("write cache entry %s: %w", rel, err)
	}
	return nil
}
