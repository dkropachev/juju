package toolproxy

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSQLiteVecStoreSyncAndSearch(t *testing.T) {
	store, err := NewSQLiteVecStore(filepath.Join(t.TempDir(), "rag.db"))
	if err != nil {
		t.Fatalf("NewSQLiteVecStore error: %v", err)
	}
	defer store.Close()

	docs := []VectorDocument{
		{Key: "file:file_read", CapabilityID: "file_read", Area: AreaFile, Text: "file read", ContentHash: "a"},
		{Key: "github:github_issue", CapabilityID: "github_issue", Area: AreaGitHub, Text: "github issue", ContentHash: "b"},
	}
	embeddings := [][]float32{
		{1, 0},
		{0, 1},
	}

	rebuilt, err := store.SyncDocuments(context.Background(), "fake-model", 2, docs, embeddings)
	if err != nil {
		t.Fatalf("SyncDocuments error: %v", err)
	}
	if !rebuilt {
		t.Fatal("expected initial sync to rebuild index")
	}

	results, err := store.Search(context.Background(), "fake-model", []float32{1, 0}, 2)
	if err != nil {
		t.Fatalf("Search error: %v", err)
	}
	if len(results) == 0 || results[0].Key != "file:file_read" {
		t.Fatalf("unexpected search results: %#v", results)
	}
}
