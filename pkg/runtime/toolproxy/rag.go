package toolproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type RetrievalInfo struct {
	Mode           string `json:"mode"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	TopK           int    `json:"top_k,omitempty"`
	IndexRebuilt   bool   `json:"index_rebuilt,omitempty"`
}

type RAGStatus struct {
	Enabled           bool       `json:"enabled"`
	Mode              string     `json:"mode,omitempty"`
	EmbeddingModel    string     `json:"embedding_model,omitempty"`
	ModelRepo         string     `json:"model_repo,omitempty"`
	CacheDir          string     `json:"cache_dir,omitempty"`
	Backend           string     `json:"backend,omitempty"`
	BackendPreference string     `json:"backend_preference,omitempty"`
	TopK              int        `json:"top_k,omitempty"`
	Indexed           bool       `json:"indexed"`
	IndexedDocs       int        `json:"indexed_docs,omitempty"`
	LastSyncAt        *time.Time `json:"last_sync_at,omitempty"`
	LastError         string     `json:"last_error,omitempty"`
	LastQueryAt       *time.Time `json:"last_query_at,omitempty"`
	LastQueryMode     string     `json:"last_query_mode,omitempty"`
	LastQueryError    string     `json:"last_query_error,omitempty"`
}

type EmbeddingProviderStatus interface {
	EmbeddingStatus() EmbeddingStatus
}

type EmbeddingStatus struct {
	Implementation string `json:"implementation,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	ModelRepo      string `json:"model_repo,omitempty"`
	CacheDir       string `json:"cache_dir,omitempty"`
}

type VectorStoreStatus interface {
	VectorStoreStatus() VectorStoreInfo
}

type VectorStoreInfo struct {
	Backend           string `json:"backend,omitempty"`
	BackendPreference string `json:"backend_preference,omitempty"`
}

type EmbeddingProvider interface {
	ModelID() string
	EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error)
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

type VectorStore interface {
	SyncDocuments(ctx context.Context, modelID string, dimension int, docs []VectorDocument, embeddings [][]float32) (bool, error)
	Search(ctx context.Context, modelID string, query []float32, limit int) ([]VectorSearchResult, error)
}

type VectorDocument struct {
	Key          string
	CapabilityID string
	Area         Area
	Text         string
	ContentHash  string
}

type VectorSearchResult struct {
	Key      string
	Distance float64
}

type serviceOptions struct {
	embedder                   EmbeddingProvider
	store                      VectorStore
	topK                       int
	stage                      OptimizationStage
	fallback                   ToolProxyFallbackHandler
	programFallback            ProgramFallbackHandler
	routerFallbackMaxAttempts  int
	adapterFallbackMaxAttempts int
}

type Option func(*serviceOptions)

func WithRAG(embedder EmbeddingProvider, store VectorStore) Option {
	return func(opts *serviceOptions) {
		opts.embedder = embedder
		opts.store = store
	}
}

func WithRAGTopK(topK int) Option {
	return func(opts *serviceOptions) {
		if topK > 0 {
			opts.topK = topK
		}
	}
}

func WithOptimizationStage(stage OptimizationStage) Option {
	return func(opts *serviceOptions) {
		opts.stage = NormalizeStage(string(stage))
	}
}

func WithFallback(handler ToolProxyFallbackHandler) Option {
	return func(opts *serviceOptions) {
		opts.fallback = handler
	}
}

func WithProgramFallback(handler ProgramFallbackHandler) Option {
	return func(opts *serviceOptions) {
		opts.programFallback = handler
	}
}

func WithRouterFallbackMaxAttempts(limit int) Option {
	return func(opts *serviceOptions) {
		if limit > 0 {
			opts.routerFallbackMaxAttempts = limit
		}
	}
}

func WithAdapterFallbackMaxAttempts(limit int) Option {
	return func(opts *serviceOptions) {
		if limit > 0 {
			opts.adapterFallbackMaxAttempts = limit
		}
	}
}

type capabilityEntry struct {
	Key        string
	Capability CapabilityDoc
	Area       Area
	Text       string
	Hash       string
}

type ragState struct {
	embedder EmbeddingProvider
	store    VectorStore
	topK     int

	mu             sync.Mutex
	entries        map[string]capabilityEntry
	indexed        bool
	lastRebuilt    bool
	lastModel      string
	lastError      string
	lastSyncAt     time.Time
	lastQueryAt    time.Time
	lastQueryMode  string
	lastQueryError string
}

func newRAGState(adapters map[Area]Adapter, embedder EmbeddingProvider, store VectorStore, topK int) *ragState {
	if embedder == nil || store == nil {
		return nil
	}
	entries := buildCapabilityEntries(adapters)
	return &ragState{
		embedder: embedder,
		store:    store,
		topK:     topK,
		entries:  entries,
	}
}

func (r *ragState) ensureIndexed(ctx context.Context) (bool, error) {
	if r == nil {
		return false, fmt.Errorf("rag is not configured")
	}

	r.mu.Lock()
	if r.indexed {
		rebuilt := r.lastRebuilt
		r.lastRebuilt = false
		r.mu.Unlock()
		return rebuilt, nil
	}
	entries := sortedCapabilityEntries(r.entries)
	r.mu.Unlock()

	texts := make([]string, 0, len(entries))
	docs := make([]VectorDocument, 0, len(entries))
	for _, entry := range entries {
		texts = append(texts, entry.Text)
		docs = append(docs, VectorDocument{
			Key:          entry.Key,
			CapabilityID: entry.Capability.ID,
			Area:         entry.Area,
			Text:         entry.Text,
			ContentHash:  entry.Hash,
		})
	}

	embeddings, err := r.embedder.EmbedDocuments(ctx, texts)
	if err != nil {
		r.mu.Lock()
		r.lastError = err.Error()
		r.lastQueryError = err.Error()
		r.lastQueryMode = "rag"
		r.lastQueryAt = time.Now()
		r.mu.Unlock()
		return false, err
	}
	if len(embeddings) != len(docs) {
		return false, fmt.Errorf("embedding count mismatch: got %d vectors for %d docs", len(embeddings), len(docs))
	}
	dimension := 0
	if len(embeddings) > 0 {
		dimension = len(embeddings[0])
	}
	rebuilt, err := r.store.SyncDocuments(ctx, r.embedder.ModelID(), dimension, docs, embeddings)
	if err != nil {
		r.mu.Lock()
		r.lastError = err.Error()
		r.lastQueryError = err.Error()
		r.lastQueryMode = "rag"
		r.lastQueryAt = time.Now()
		r.mu.Unlock()
		return false, err
	}

	r.mu.Lock()
	r.indexed = true
	r.lastRebuilt = rebuilt
	r.lastModel = r.embedder.ModelID()
	r.lastError = ""
	r.lastSyncAt = time.Now()
	r.mu.Unlock()
	return rebuilt, nil
}

func (r *ragState) search(ctx context.Context, req *Request) ([]capabilityEntry, []CapabilityCandidate, RetrievalInfo, error) {
	retrieval := RetrievalInfo{
		Mode:           "lexical",
		EmbeddingModel: "",
		TopK:           r.topK,
	}
	if r == nil {
		return nil, nil, retrieval, fmt.Errorf("rag is not configured")
	}
	rebuilt, err := r.ensureIndexed(ctx)
	if err != nil {
		r.recordQuery("rag", err.Error())
		return nil, nil, retrieval, err
	}

	queryText := buildQueryText(req)
	queryEmbedding, err := r.embedder.EmbedQuery(ctx, queryText)
	if err != nil {
		r.recordQuery("rag", err.Error())
		return nil, nil, retrieval, err
	}

	results, err := r.store.Search(ctx, r.embedder.ModelID(), queryEmbedding, r.topK)
	if err != nil {
		r.recordQuery("rag", err.Error())
		return nil, nil, retrieval, err
	}

	r.mu.Lock()
	filtered := make([]capabilityEntry, 0, len(results))
	candidates := make([]CapabilityCandidate, 0, len(results))
	for _, result := range results {
		entry, ok := r.entries[result.Key]
		if !ok {
			continue
		}
		filtered = append(filtered, entry)
		distance := result.Distance
		candidates = append(candidates, CapabilityCandidate{
			ID:       entry.Capability.ID,
			Score:    max(1, 100-int(distance*100)),
			Distance: &distance,
		})
	}
	r.mu.Unlock()

	retrieval = RetrievalInfo{
		Mode:           "rag",
		EmbeddingModel: r.embedder.ModelID(),
		TopK:           r.topK,
		IndexRebuilt:   rebuilt,
	}
	r.recordQuery("rag", "")
	return filtered, candidates, retrieval, nil
}

func (r *ragState) recordQuery(mode, errText string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastQueryAt = time.Now()
	r.lastQueryMode = mode
	r.lastQueryError = errText
	if errText != "" {
		r.lastError = errText
	}
}

func (r *ragState) status() RAGStatus {
	if r == nil {
		return RAGStatus{Enabled: false}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	status := RAGStatus{
		Enabled:        true,
		Mode:           "rag",
		EmbeddingModel: r.lastModel,
		TopK:           r.topK,
		Indexed:        r.indexed,
		IndexedDocs:    len(r.entries),
		LastError:      r.lastError,
		LastQueryMode:  r.lastQueryMode,
		LastQueryError: r.lastQueryError,
	}
	if !r.lastSyncAt.IsZero() {
		ts := r.lastSyncAt
		status.LastSyncAt = &ts
	}
	if !r.lastQueryAt.IsZero() {
		ts := r.lastQueryAt
		status.LastQueryAt = &ts
	}
	if r.embedder != nil {
		status.EmbeddingModel = r.embedder.ModelID()
		if s, ok := r.embedder.(EmbeddingProviderStatus); ok {
			info := s.EmbeddingStatus()
			if info.ModelRepo != "" {
				status.ModelRepo = info.ModelRepo
			}
			if info.CacheDir != "" {
				status.CacheDir = info.CacheDir
			}
		}
	}
	if r.store != nil {
		if s, ok := r.store.(VectorStoreStatus); ok {
			info := s.VectorStoreStatus()
			status.Backend = info.Backend
			status.BackendPreference = info.BackendPreference
		}
	}
	return status
}

func buildCapabilityEntries(adapters map[Area]Adapter) map[string]capabilityEntry {
	entries := make(map[string]capabilityEntry)
	for area, adapter := range adapters {
		for _, capability := range adapter.Capabilities() {
			key := capabilityKey(area, capability.ID)
			text := capabilityDocumentText(area, capability)
			entries[key] = capabilityEntry{
				Key:        key,
				Capability: capability,
				Area:       area,
				Text:       text,
				Hash:       hashText(text),
			}
		}
	}
	return entries
}

func sortedCapabilityEntries(entries map[string]capabilityEntry) []capabilityEntry {
	out := make([]capabilityEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func capabilityKey(area Area, capabilityID string) string {
	return string(area) + ":" + capabilityID
}

func capabilityDocumentText(area Area, capability CapabilityDoc) string {
	payload := map[string]interface{}{
		"area":         area,
		"capability":   capability.ID,
		"description":  capability.Description,
		"actions":      capability.Actions,
		"target_kinds": capability.TargetKinds,
		"returns":      capability.Returns,
		"keywords":     capability.Keywords,
		"where_hints":  capability.WhereHints,
		"return_hints": capability.ReturnHints,
	}
	data, err := json.Marshal(payload)
	if err == nil {
		return string(data)
	}
	return fmt.Sprintf("%s %s %s", area, capability.ID, capability.Description)
}

func buildQueryText(req *Request) string {
	payload := map[string]interface{}{
		"area":          req.Area,
		"action":        req.Action,
		"target_kind":   req.TargetKind,
		"where":         req.Where,
		"what":          req.What,
		"return":        req.ReturnType,
		"return_detail": req.ReturnDetail,
		"constraints":   req.Constraints,
		"guard":         req.Guard,
		"query":         req.Query,
	}
	data, err := json.Marshal(payload)
	if err == nil {
		return string(data)
	}
	return strings.Join([]string{string(req.Area), string(req.Action), string(req.TargetKind), req.Where, req.What, string(req.ReturnType), req.ReturnDetail, req.Query}, " ")
}

func hashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
