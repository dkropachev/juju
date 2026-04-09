package artifacts

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	_ "modernc.org/sqlite"
)

type textArtifactRecord struct {
	Ref       domain.ArtifactRef `json:"ref"`
	CreatedAt time.Time          `json:"created_at"`
	Content   string             `json:"content"`
}

type Store struct {
	baseDir string
	db      *sql.DB
}

func NewStore(baseDir string) (*Store, error) {
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create artifact dir: %w", err)
	}
	dbPath := filepath.Join(baseDir, "artifacts.db")
	db, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open artifacts db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS text_artifacts (
			id TEXT PRIMARY KEY,
			record_json BLOB NOT NULL,
			created_at TEXT NOT NULL
		)
	`); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate artifacts db: %w", err)
	}
	return &Store{baseDir: baseDir, db: db}, nil
}

func (s *Store) PutText(conversationID domain.ConversationID, kind string, metadata map[string]string, content string) (domain.ArtifactRef, error) {
	if kind == "" {
		kind = "text"
	}
	now := time.Now()
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%s|%d", conversationID.String(), kind, content, now.UnixNano())))
	id := hex.EncodeToString(sum[:])
	handle := "artifact://" + id

	ref := domain.ArtifactRef{
		Handle:    handle,
		Kind:      kind,
		MimeType:  "text/plain",
		ByteCount: len([]byte(content)),
		Summary:   summarize(content),
		Metadata:  metadata,
	}

	record := textArtifactRecord{
		Ref:       ref,
		CreatedAt: now,
		Content:   content,
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return domain.ArtifactRef{}, fmt.Errorf("marshal artifact: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO text_artifacts (id, record_json, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			record_json = excluded.record_json,
			created_at = excluded.created_at
	`, id, data, now.Format(time.RFC3339Nano))
	if err != nil {
		return domain.ArtifactRef{}, fmt.Errorf("write artifact: %w", err)
	}
	return ref, nil
}

func (s *Store) GetText(handle string) (domain.ArtifactRef, string, error) {
	id, err := parseHandle(handle)
	if err != nil {
		return domain.ArtifactRef{}, "", err
	}
	var data []byte
	if err := s.db.QueryRow(`SELECT record_json FROM text_artifacts WHERE id = ?`, id).Scan(&data); err != nil {
		if err == sql.ErrNoRows {
			return domain.ArtifactRef{}, "", fmt.Errorf("read artifact: %w", err)
		}
		return domain.ArtifactRef{}, "", fmt.Errorf("read artifact: %w", err)
	}
	var record textArtifactRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return domain.ArtifactRef{}, "", fmt.Errorf("decode artifact: %w", err)
	}
	return record.Ref, record.Content, nil
}

func (s *Store) ReadSlice(handle string, headLines, tailLines int) (domain.ArtifactRef, string, error) {
	ref, content, err := s.GetText(handle)
	if err != nil {
		return domain.ArtifactRef{}, "", err
	}
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) <= headLines+tailLines+1 {
		return ref, strings.TrimSpace(content), nil
	}
	var out []string
	out = append(out, lines[:headLines]...)
	out = append(out, fmt.Sprintf("... [%d lines omitted] ...", len(lines)-headLines-tailLines))
	out = append(out, lines[len(lines)-tailLines:]...)
	return ref, strings.Join(out, "\n"), nil
}

func parseHandle(handle string) (string, error) {
	const prefix = "artifact://"
	if !strings.HasPrefix(handle, prefix) {
		return "", fmt.Errorf("invalid artifact handle: %s", handle)
	}
	id := strings.TrimPrefix(handle, prefix)
	if id == "" {
		return "", fmt.Errorf("invalid artifact handle: %s", handle)
	}
	return id, nil
}

func summarize(content string) string {
	content = strings.Join(strings.Fields(content), " ")
	if len(content) <= 160 {
		return content
	}
	return content[:160] + "..."
}
