# Facts Subsystem Plan

## Summary

Build a first-class `facts` subsystem separate from `tool_proxy`, but reuse the same embedding provider and SQLite vector infrastructure already added for proxy RAG.

Facts are durable, artifact-linked knowledge records that can be scoped to repo/module/file/type/method and automatically injected into delegated runs when Juju starts working on a concrete subject.

## Key Changes

### Core model

Add a new runtime package, ideally `pkg/runtime/facts`, with these records:

- `FactRecord`
  - `id`
  - `kind`: `derived|curated`
  - `type`
  - `title`
  - `content`
  - `scope_chain`
  - `tags`
  - `artifact_handle`
  - `source_path`
  - `source_hash`
  - `embedding_model`
  - `embedding_dim`
  - `content_hash`
  - `status`: `active|stale|invalidated`
  - `created_at`
  - `updated_at`
  - `invalidated_at`

- `ScopeSegment`
  - `level`: `repo|module|file|type|method`
  - `value`

- `FactQuery`
  - `subject`
  - `types`
  - `scope_chain`
  - `limit`
  - `include_repo_ancestors`
  - `include_stale`

- `FactResult`
  - `fact`
  - `score`
  - `scope_distance`
  - `match_reason`

Suggested `type` enum:

- `security`
- `api`
- `code`
- `threadsafety`
- `cicd`
- `testing`
- `architecture`
- `performance`
- `database`
- `operability`

### Storage

Use SQLite in a dedicated facts DB, not session analytics tables.

Tables:

- `facts`
- `fact_scope_segments`
- `fact_meta`
- `fact_embeddings` or vector virtual table depending on backend
- `fact_events` for invalidation/update audit

Reuse the same vector-store abstraction pattern as `tool_proxy`:

- preferred backend: `sqlite-vec`
- fallback backend: SQLite blob vectors + Go cosine search

Do not duplicate embedding logic. Refactor the current vector primitives into a shared package or shared runtime component that both `tool_proxy` and `facts` use.

### Artifact linkage and invalidation

Facts must be linked to artifact infrastructure directly.

Rules:

- `derived` facts always reference an `artifact_handle`
- `derived` facts also store `source_hash`
- if artifact content changes or `source_hash` no longer matches, mark the fact `stale`
- if artifact disappears or source becomes invalid, mark `invalidated`
- re-embedding is triggered when:
  - content changes
  - embedding model changes
  - embedding dimension changes

`curated` facts may omit artifact linkage but still carry scope chain and embeddings.

### Fact creation paths

Implement these first:

1. `facts_ingest`
   - Accepts:
     - `type`
     - `title`
     - `content`
     - `scope_chain`
     - optional `artifact_handle`
     - optional `source_path`
     - optional `source_hash`
     - `kind`
     - optional `tags`
   - Computes embedding and stores fact

2. `facts_ingest_from_artifact`
   - Reads artifact text
   - Creates one or more facts from explicit input
   - Minimal v1 behavior: one fact per call, not automatic extraction

3. `facts_invalidate`
   - By `id`, `artifact_handle`, `source_path`, or scope prefix

4. `facts_query`
   - Hybrid retrieval:
     - hard filter by active facts
     - hard filter by type if requested
     - hard filter by scope ancestry/proximity
     - vector similarity over subject text
     - rerank by scope distance and exact type/scope matches

### Scope semantics

Use ordered ancestry, not flat tags.

Examples:

- repo: `github.com/dkropachev/juju`
- module: `pkg/runtime/toolproxy`
- file: `pkg/runtime/toolproxy/service.go`
- type: `Service`
- method: `Execute`

Retrieval policy:

- exact method/function scope wins
- then type
- then file
- then module
- then repo
- semantic score only reranks within compatible scope bands
- repo-wide facts should not outrank file/method facts unless local facts are absent

### Automatic use by agents

Inject facts into delegated runs and any scoped execution entrypoint.

At delegated run start:

1. infer target scope from:
   - explicit file paths in prompt
   - symbol names
   - selected composite plan target file
   - verification targets
2. build a `FactQuery` from:
   - prompt text as `subject`
   - inferred scope chain
   - optional type hints from prompt keywords
3. fetch top facts
4. render a compact facts block into the delegated prompt before execution

Do this in:

- `implement` delegated runs
- `investigate` delegated runs
- optionally `verify` runs if target scope is explicit

Do not inject facts into every generic chat turn. Only inject when a concrete scope or subject can be inferred.

### Prompt injection format

Use a compact block like:

```xml
<facts>
  <fact type="threadsafety" scope="file:pkg/runtime/toolproxy/service.go" source="artifact://...">
    Avoid concurrent writes to the same proxy cache entry without store-level locking.
  </fact>
</facts>
```

Cap by count and character budget. If no facts are found, inject nothing.

### CLI / UX

Add dedicated slash commands:

- `/facts query <text>`
- `/facts scope <repo|module|file|type|method>`
- `/facts add ...`
- `/facts stale`
- `/facts invalidate ...`
- `/facts rebuild`

Minimal v1 reporting:

- total active facts
- stale facts
- facts by type
- facts by scope level
- embedding backend/model
- last rebuild
- last error

## Test Plan

Add focused coverage for:

- scope chain storage and ancestry matching
- artifact-linked invalidation on source hash change
- fact ingestion and retrieval ranking
- stale vs active filtering
- automatic fact injection into delegated prompts
- backend fallback from `sqlite-vec` to blob vectors
- embedding model change causing re-embed/rebuild
- CLI query and scope views

## Implementation Order

1. Shared embedding/vector abstractions extraction from `tool_proxy`
2. `pkg/runtime/facts` storage + schema
3. `facts_ingest`, `facts_query`, `facts_invalidate`
4. artifact-linked invalidation logic
5. delegated-run automatic retrieval/injection
6. CLI reporting and maintenance commands
7. tests and migration/backfill support

## Assumptions

- Facts are a separate subsystem from `tool_proxy`
- `tool_proxy` and `facts` share embedding/vector infrastructure
- `derived` and `curated` facts are both needed
- v1 fact creation is explicit, not fully automatic extraction from all artifacts
- automatic use is limited to scoped agent/delegated runs, not all prompts
