package toolproxy

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/ncruces"
	sqlite3 "github.com/ncruces/go-sqlite3"
	ncrucesdriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	_ "modernc.org/sqlite"
)

const (
	vectorBackendSQLiteVec  = "sqlite-vec"
	vectorBackendSQLiteBlob = "sqlite-blob"
)

type SQLiteVecStore struct {
	db               *sql.DB
	backend          string
	preferredBackend string
	mu               sync.Mutex
}

var sqliteVecRuntimeOnce sync.Once

func NewSQLiteVecStore(path string, preferences ...string) (*SQLiteVecStore, error) {
	preferred := "auto"
	if len(preferences) > 0 && strings.TrimSpace(preferences[0]) != "" {
		preferred = strings.TrimSpace(preferences[0])
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create rag db dir: %w", err)
	}

	if preferred != vectorBackendSQLiteBlob {
		if db, err := openSQLiteVecDB(path); err == nil {
			store := &SQLiteVecStore{db: db, backend: vectorBackendSQLiteVec, preferredBackend: preferred}
			if err := store.ensureBaseSchema(); err == nil {
				return store, nil
			}
			_ = db.Close()
		} else if preferred == vectorBackendSQLiteVec {
			return nil, fmt.Errorf("open sqlite-vec store: %w", err)
		}
	}
	if preferred == vectorBackendSQLiteVec {
		return nil, fmt.Errorf("sqlite-vec backend requested but unavailable")
	}

	db, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open fallback sqlite vector store: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &SQLiteVecStore{db: db, backend: vectorBackendSQLiteBlob, preferredBackend: preferred}
	if err := store.ensureBaseSchema(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteVecStore) VectorStoreStatus() VectorStoreInfo {
	if s == nil {
		return VectorStoreInfo{}
	}
	return VectorStoreInfo{
		Backend:           s.backend,
		BackendPreference: s.preferredBackend,
	}
}

func openSQLiteVecDB(path string) (*sql.DB, error) {
	sqliteVecRuntimeOnce.Do(func() {
		sqlite3.RuntimeConfig = wazero.NewRuntimeConfigInterpreter().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesThreads)
	})
	_ = sqlitevec.SerializeFloat32
	db, err := ncrucesdriver.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", nil)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (s *SQLiteVecStore) ensureBaseSchema() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("sqlite vector store is not initialized")
	}
	_, err := s.db.Exec(`
		PRAGMA journal_mode=WAL;
		PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS rag_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS rag_capability_docs (
			id INTEGER PRIMARY KEY,
			doc_key TEXT NOT NULL UNIQUE,
			model_id TEXT NOT NULL,
			capability_id TEXT NOT NULL,
			area TEXT NOT NULL,
			text_payload TEXT NOT NULL,
			content_hash TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
	`)
	if err != nil {
		return fmt.Errorf("migrate rag base schema: %w", err)
	}
	if s.backend == vectorBackendSQLiteBlob {
		if _, err := s.db.Exec(`
			CREATE TABLE IF NOT EXISTS rag_capability_vectors (
				document_id INTEGER PRIMARY KEY,
				embedding BLOB NOT NULL,
				FOREIGN KEY(document_id) REFERENCES rag_capability_docs(id) ON DELETE CASCADE
			);
		`); err != nil {
			return fmt.Errorf("migrate rag blob schema: %w", err)
		}
	}
	return nil
}

func (s *SQLiteVecStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *SQLiteVecStore) SyncDocuments(ctx context.Context, modelID string, dimension int, docs []VectorDocument, embeddings [][]float32) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rebuild, err := s.needsRebuild(ctx, modelID, dimension, docs)
	if err != nil {
		return false, err
	}
	if !rebuild {
		return false, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin rag sync: %w", err)
	}
	defer tx.Rollback()

	if s.backend == vectorBackendSQLiteVec {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS rag_capability_vec`); err != nil {
			return false, fmt.Errorf("drop rag vector table: %w", err)
		}
		createVecSQL := fmt.Sprintf(`CREATE VIRTUAL TABLE rag_capability_vec USING vec0(document_id integer primary key, embedding float[%d] distance_metric=cosine)`, dimension)
		if _, err := tx.ExecContext(ctx, createVecSQL); err != nil {
			return false, fmt.Errorf("create rag vector table: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `DELETE FROM rag_capability_vectors`); err != nil {
			return false, fmt.Errorf("clear rag blob vectors: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM rag_capability_docs`); err != nil {
		return false, fmt.Errorf("clear rag docs: %w", err)
	}

	docStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO rag_capability_docs (id, doc_key, model_id, capability_id, area, text_payload, content_hash, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return false, fmt.Errorf("prepare rag docs insert: %w", err)
	}
	defer docStmt.Close()

	var vecStmt *sql.Stmt
	if s.backend == vectorBackendSQLiteVec {
		vecStmt, err = tx.PrepareContext(ctx, `INSERT INTO rag_capability_vec (document_id, embedding) VALUES (?, ?)`)
	} else {
		vecStmt, err = tx.PrepareContext(ctx, `INSERT INTO rag_capability_vectors (document_id, embedding) VALUES (?, ?)`)
	}
	if err != nil {
		return false, fmt.Errorf("prepare rag vector insert: %w", err)
	}
	defer vecStmt.Close()

	now := time.Now().Format(time.RFC3339Nano)
	for idx, doc := range docs {
		id := idx + 1
		if _, err := docStmt.ExecContext(ctx, id, doc.Key, modelID, doc.CapabilityID, doc.Area, doc.Text, doc.ContentHash, now); err != nil {
			return false, fmt.Errorf("insert rag doc %s: %w", doc.Key, err)
		}
		serialized, err := sqlitevec.SerializeFloat32(embeddings[idx])
		if err != nil {
			return false, fmt.Errorf("serialize rag vector %s: %w", doc.Key, err)
		}
		if _, err := vecStmt.ExecContext(ctx, id, serialized); err != nil {
			return false, fmt.Errorf("insert rag vector %s: %w", doc.Key, err)
		}
	}

	if err := s.upsertMetaTx(ctx, tx, "model_id", modelID); err != nil {
		return false, err
	}
	if err := s.upsertMetaTx(ctx, tx, "dimension", fmt.Sprintf("%d", dimension)); err != nil {
		return false, err
	}
	if err := s.upsertMetaTx(ctx, tx, "backend", s.backend); err != nil {
		return false, err
	}
	payload, _ := json.Marshal(docs)
	if err := s.upsertMetaTx(ctx, tx, "docs_hash", hashText(string(payload))); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit rag sync: %w", err)
	}
	return true, nil
}

func (s *SQLiteVecStore) Search(ctx context.Context, modelID string, query []float32, limit int) ([]VectorSearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.backend == vectorBackendSQLiteVec {
		return s.searchSQLiteVec(ctx, modelID, query, limit)
	}
	return s.searchSQLiteBlob(ctx, modelID, query, limit)
}

func (s *SQLiteVecStore) searchSQLiteVec(ctx context.Context, modelID string, query []float32, limit int) ([]VectorSearchResult, error) {
	serialized, err := sqlitevec.SerializeFloat32(query)
	if err != nil {
		return nil, fmt.Errorf("serialize query vector: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `
		WITH knn AS (
			SELECT document_id, distance
			FROM rag_capability_vec
			WHERE embedding MATCH ?
			  AND k = ?
		)
		SELECT d.doc_key, knn.distance
		FROM knn
		JOIN rag_capability_docs d ON d.id = knn.document_id
		WHERE d.model_id = ?
		ORDER BY knn.distance ASC, d.doc_key ASC
	`, serialized, limit, modelID)
	if err != nil {
		return nil, fmt.Errorf("query rag vectors: %w", err)
	}
	defer rows.Close()

	var out []VectorSearchResult
	for rows.Next() {
		var item VectorSearchResult
		if err := rows.Scan(&item.Key, &item.Distance); err != nil {
			return nil, fmt.Errorf("scan rag vector result: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *SQLiteVecStore) searchSQLiteBlob(ctx context.Context, modelID string, query []float32, limit int) ([]VectorSearchResult, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.doc_key, v.embedding
		FROM rag_capability_docs d
		JOIN rag_capability_vectors v ON v.document_id = d.id
		WHERE d.model_id = ?
	`, modelID)
	if err != nil {
		return nil, fmt.Errorf("query rag blob vectors: %w", err)
	}
	defer rows.Close()

	var out []VectorSearchResult
	for rows.Next() {
		var key string
		var blob []byte
		if err := rows.Scan(&key, &blob); err != nil {
			return nil, fmt.Errorf("scan rag blob vector: %w", err)
		}
		vector, err := deserializeFloat32(blob)
		if err != nil {
			return nil, fmt.Errorf("decode rag blob vector: %w", err)
		}
		out = append(out, VectorSearchResult{
			Key:      key,
			Distance: cosineDistance(query, vector),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Distance == out[j].Distance {
			return out[i].Key < out[j].Key
		}
		return out[i].Distance < out[j].Distance
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *SQLiteVecStore) needsRebuild(ctx context.Context, modelID string, dimension int, docs []VectorDocument) (bool, error) {
	var currentModel, dimStr, docsHash, backend string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM rag_meta WHERE key = 'model_id'`).Scan(&currentModel)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM rag_meta WHERE key = 'dimension'`).Scan(&dimStr)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM rag_meta WHERE key = 'docs_hash'`).Scan(&docsHash)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM rag_meta WHERE key = 'backend'`).Scan(&backend)
	payload, _ := json.Marshal(docs)
	expectedHash := hashText(string(payload))
	if currentModel != modelID || dimStr != fmt.Sprintf("%d", dimension) || docsHash != expectedHash || backend != s.backend {
		return true, nil
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rag_capability_docs`).Scan(&count); err != nil {
		return true, nil
	}
	return count != len(docs), nil
}

func (s *SQLiteVecStore) upsertMetaTx(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO rag_meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	if err != nil {
		return fmt.Errorf("upsert rag meta %s: %w", key, err)
	}
	return nil
}

func deserializeFloat32(blob []byte) ([]float32, error) {
	if len(blob)%4 != 0 {
		return nil, fmt.Errorf("invalid float32 blob size: %d", len(blob))
	}
	out := make([]float32, len(blob)/4)
	for i := range out {
		bits := binary.LittleEndian.Uint32(blob[i*4 : i*4+4])
		out[i] = math.Float32frombits(bits)
	}
	return out, nil
}

func cosineDistance(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 1
	}
	var dot, magA, magB float64
	for i := range a {
		x := float64(a[i])
		y := float64(b[i])
		dot += x * y
		magA += x * x
		magB += y * y
	}
	if magA == 0 || magB == 0 {
		return 1
	}
	return 1 - (dot / (math.Sqrt(magA) * math.Sqrt(magB)))
}
