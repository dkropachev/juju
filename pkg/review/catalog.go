package review

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

type Catalog struct {
	reviewTypes map[string]ReviewTypeSpec
	rules       map[string]RuleSpec
}

func BuiltinCatalog() Catalog {
	rules := []RuleSpec{
		{
			ID:           "arch_boundary_clarity",
			ShortName:    "boundary clarity",
			LongName:     "Architectural Boundary Clarity",
			Description:  "Changes should preserve or improve file-local boundaries, avoid leaking responsibilities, and keep coupling intentional.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorAIFileReview,
			Version:      "v1",
		},
		{
			ID:           "arch_change_scope",
			ShortName:    "change scope",
			LongName:     "Architectural Change Scope",
			Description:  "The implementation should stay within the smallest coherent surface and avoid incidental abstractions or temporary structure.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorAIFileReview,
			Version:      "v1",
		},
		{
			ID:           "arch_forbidden_imports",
			ShortName:    "forbidden imports",
			LongName:     "Forbidden Imports Between Layers",
			Description:  "Files should not import local packages that violate inferred architectural boundaries.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_layer_direction",
			ShortName:    "layer direction",
			LongName:     "Layer Dependency Direction",
			Description:  "Local package dependencies should follow allowed dependency direction instead of reaching upward across layers.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_cycle_detection",
			ShortName:    "cycle detection",
			LongName:     "Package Cycle Detection",
			Description:  "Local package dependencies should not create import cycles.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_dto_leakage",
			ShortName:    "dto leakage",
			LongName:     "DTO Leakage Across Layers",
			Description:  "Application or domain code should not depend directly on transport DTO, protobuf, or API packages.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_direct_infra_usage",
			ShortName:    "direct db/http usage",
			LongName:     "Direct DB or HTTP Usage Outside Adapters",
			Description:  "Direct database or HTTP dependencies should stay inside adapter-oriented code.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_env_config_access",
			ShortName:    "env access placement",
			LongName:     "Environment Access Placement",
			Description:  "Environment variable reads should stay in config-oriented or entrypoint code instead of spreading through feature logic.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_global_mutable_state",
			ShortName:    "global mutable state",
			LongName:     "Global Mutable State",
			Description:  "Package-level mutable state should be avoided because it creates hidden coupling and test fragility.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_boundary_leakage",
			ShortName:    "boundary leakage",
			LongName:     "Boundary Leakage",
			Description:  "Package APIs should not expose transport-like or adapter-only concepts through signatures in boundary-sensitive packages.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v2",
		},
		{
			ID:           "arch_context_propagation",
			ShortName:    "context propagation",
			LongName:     "Context Propagation",
			Description:  "Exported or externally-invoked functions performing outbound work should accept and preserve context instead of dropping cancellation and tracing signals.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_resource_lifecycle",
			ShortName:    "resource lifecycle",
			LongName:     "Resource Lifecycle Discipline",
			Description:  "Functions that open, start, acquire, or begin resources should finalize them with close, stop, release, commit, rollback, or cancel semantics.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_cross_layer_utils",
			ShortName:    "cross-layer utils",
			LongName:     "Cross-Layer Utility Shortcuts",
			Description:  "Utility-style packages should not become cross-layer shortcuts for adapter or service concerns.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "arch_dependency_explosion",
			ShortName:    "dependency explosion",
			LongName:     "Dependency Explosion",
			Description:  "Packages with broad local fan-out across too many inferred layers should be reviewed for excessive coupling.",
			ReviewTypeID: "architectural",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_input_validation",
			ShortName:    "input validation",
			LongName:     "Security Input Validation",
			Description:  "Code that accepts external input should validate, constrain, or sanitize it instead of trusting it by default.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorAIFileReview,
			Version:      "v1",
		},
		{
			ID:           "security_secret_handling",
			ShortName:    "secret handling",
			LongName:     "Security Secret Handling",
			Description:  "Code must not embed hard-coded credentials, private keys, or weaken secret handling.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorSecretScan,
			Version:      "v1",
		},
		{
			ID:           "security_insecure_transport",
			ShortName:    "insecure transport",
			LongName:     "Security Insecure Transport",
			Description:  "Code must not disable TLS verification or introduce obvious insecure transport patterns such as InsecureSkipVerify or cleartext http URLs in runtime paths.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorInsecureTransportScan,
			Version:      "v1",
		},
		{
			ID:           "security_raw_query_construction",
			ShortName:    "raw query construction",
			LongName:     "Raw Query Construction",
			Description:  "Code should not build SQL queries with string formatting or concatenation in a way that can bypass parameter binding.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_insecure_crypto",
			ShortName:    "insecure crypto",
			LongName:     "Insecure Crypto Usage",
			Description:  "Code should avoid obviously insecure cryptographic primitives such as MD5, DES, RC4, or SHA1 in security-sensitive paths.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_unsafe_secret_logging",
			ShortName:    "unsafe secret logging",
			LongName:     "Unsafe Logging Of Secrets",
			Description:  "Logging calls should not include tokens, passwords, API keys, authorization headers, or similar secret-bearing values.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_path_traversal",
			ShortName:    "path traversal",
			LongName:     "Path Traversal Patterns",
			Description:  "File access paths built from request or user-controlled names should be validated before use.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_input_to_sink",
			ShortName:    "input to sink",
			LongName:     "Input To Sink Heuristic",
			Description:  "Untrusted-looking inputs should not flow directly into filesystem, SQL formatting, command execution, or outbound request sinks.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v2",
		},
		{
			ID:           "security_missing_validation",
			ShortName:    "missing validation",
			LongName:     "Missing Validation",
			Description:  "Request-derived values should be validated, parsed, or constrained before they steer control flow or reach sensitive sinks.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_missing_authorization",
			ShortName:    "missing authorization",
			LongName:     "Missing Authorization",
			Description:  "Mutating handlers and service entrypoints should show an authentication or authorization guard before privileged work.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_ssrf_patterns",
			ShortName:    "ssrf patterns",
			LongName:     "SSRF Patterns",
			Description:  "Tainted request data should not directly shape outbound URLs, hosts, or request builders.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_unsafe_deserialization",
			ShortName:    "unsafe deserialization",
			LongName:     "Unsafe Deserialization",
			Description:  "Untrusted payloads decoded into permissive structures should be validated before use.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "security_secret_propagation",
			ShortName:    "secret propagation",
			LongName:     "Secret Propagation",
			Description:  "Secret-like values should not be copied into logs, URLs, headers, or other inappropriate outputs.",
			ReviewTypeID: "security",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "backend_behavior_verification",
			ShortName:    "behavior verification",
			LongName:     "Backend Behavior Verification",
			Description:  "Backend changes should preserve observable behavior and leave a credible verification path for the changed package.",
			ReviewTypeID: "backend_qa",
			Evaluator:    EvaluatorGoTest,
			Version:      "v1",
		},
		{
			ID:           "backend_error_paths",
			ShortName:    "error paths",
			LongName:     "Backend Error Path Handling",
			Description:  "Backend code should handle failures explicitly and return actionable errors instead of silently swallowing them.",
			ReviewTypeID: "backend_qa",
			Evaluator:    EvaluatorAIFileReview,
			Version:      "v1",
		},
		{
			ID:           "qa_missing_tests",
			ShortName:    "missing tests",
			LongName:     "Missing Tests For Code",
			Description:  "Packages with implementation code should have nearby tests.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_weak_assertions",
			ShortName:    "weak assertions",
			LongName:     "Weak Test Assertions",
			Description:  "Tests should make concrete assertions instead of running without verification.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_sleep_based_tests",
			ShortName:    "sleep-based tests",
			LongName:     "Sleep Based Tests",
			Description:  "Tests should not coordinate on time.Sleep when deterministic synchronization is available.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_skipped_tests",
			ShortName:    "skipped tests",
			LongName:     "Skipped Tests",
			Description:  "Skipped tests should be treated as review debt in the affected package.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_no_negative_tests",
			ShortName:    "no negative tests",
			LongName:     "Missing Negative Tests",
			Description:  "Packages should include at least one negative-path test when behavior can fail or reject input.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_sql_change_testing",
			ShortName:    "sql change testing",
			LongName:     "SQL Change Test Obligation",
			Description:  "SQL and CQL files that change schema or data behavior should be covered by migration, parser, or integration verification nearby.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_precise_test_obligations",
			ShortName:    "precise obligations",
			LongName:     "Precise Test Obligations",
			Description:  "Packages with retries, cancellation-sensitive work, or external IO should carry targeted regression and negative-path test obligations.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v2",
		},
		{
			ID:           "qa_edge_case_obligations",
			ShortName:    "edge-case obligations",
			LongName:     "Missing Edge-Case Coverage",
			Description:  "Packages with cancellation, retries, nil handling, or query mutation behavior should carry corresponding edge-case test obligations.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_retry_logic_untested",
			ShortName:    "retry untested",
			LongName:     "Retry Logic Untested",
			Description:  "Packages with retry-sensitive behavior should show retry-oriented tests instead of generic happy-path coverage only.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_concurrency_gaps",
			ShortName:    "concurrency gaps",
			LongName:     "Concurrency Test Gaps",
			Description:  "Concurrency-heavy packages should include tests that exercise goroutines, channels, locks, or waitgroups explicitly.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_mock_only_integration",
			ShortName:    "mock-only integration",
			LongName:     "Mock-Only Integration Coverage",
			Description:  "Packages with external IO should not rely entirely on fake or mock-oriented tests when integration behavior matters.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "qa_regression_obligations",
			ShortName:    "regression obligations",
			LongName:     "Regression Test Obligations",
			Description:  "Packages with exported behavior, query changes, or retry/cancel/error paths should carry regression-oriented test obligations.",
			ReviewTypeID: "qa",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_io_in_loops",
			ShortName:    "io in loops",
			LongName:     "I/O In Loops",
			Description:  "Hot loop bodies should avoid obvious filesystem or network I/O that multiplies latency and cost with collection size.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_blocking_async",
			ShortName:    "blocking async paths",
			LongName:     "Blocking Calls In Async Paths",
			Description:  "Goroutine-based async paths should avoid obvious blocking filesystem, network, or sleep calls.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_n_plus_one",
			ShortName:    "n+1 patterns",
			LongName:     "N+1 Query Patterns",
			Description:  "Database queries inside loops should be treated as likely N+1 behavior.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_excessive_allocations",
			ShortName:    "excessive allocations",
			LongName:     "Excessive Allocations",
			Description:  "Repeated allocations inside loops are a low-effort performance smell worth reviewing.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_logging_hot_paths",
			ShortName:    "logging in hot paths",
			LongName:     "Logging In Hot Paths",
			Description:  "Loop-heavy or handler-heavy paths should avoid noisy logging in hot sections.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_repeated_expensive_work",
			ShortName:    "repeated expensive work",
			LongName:     "Repeated Expensive Work",
			Description:  "Repeated compilation, parsing, or similar expensive work inside loops should be hoisted or cached.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_lock_plus_io",
			ShortName:    "lock plus io",
			LongName:     "Lock Held During IO",
			Description:  "Holding a lock while performing filesystem or network IO risks contention and tail-latency amplification.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v2",
		},
		{
			ID:           "performance_lock_contention",
			ShortName:    "lock contention",
			LongName:     "Lock Contention Risk",
			Description:  "Packages with repeated lock usage across multiple exported entrypoints should be reviewed for contention and serialization hotspots.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_missing_batching",
			ShortName:    "missing batching",
			LongName:     "Missing Batching",
			Description:  "Per-item external or database work should use available batch-oriented helpers where the repo already exposes them.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_cache_inefficiency",
			ShortName:    "cache inefficiency",
			LongName:     "Cache Inefficiency",
			Description:  "Repeated expensive calls should reuse cache-oriented helpers or avoid identical lookups in the same path.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_memory_growth",
			ShortName:    "memory growth",
			LongName:     "Memory Growth Risk",
			Description:  "Unbounded append or map growth driven by request-scoped input should be reviewed for capping, reset, or eviction semantics.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_retry_amplification",
			ShortName:    "retry amplification",
			LongName:     "Retry Amplification",
			Description:  "Nested or fan-out-heavy retry behavior can amplify latency and load when it wraps external work.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_cql_allow_filtering",
			ShortName:    "cql allow filtering",
			LongName:     "CQL ALLOW FILTERING",
			Description:  "CQL statements should avoid ALLOW FILTERING because it often indicates unbounded or inefficient reads.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_cql_select_star",
			ShortName:    "cql select star",
			LongName:     "CQL SELECT *",
			Description:  "CQL queries should avoid SELECT * when a narrow projection is practical.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "performance_sql_select_star",
			ShortName:    "sql select star",
			LongName:     "SQL SELECT *",
			Description:  "SQL queries should avoid SELECT * when a narrow projection is practical.",
			ReviewTypeID: "performance",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_missing_timeouts",
			ShortName:    "missing timeouts",
			LongName:     "Missing Outbound Timeouts",
			Description:  "Outbound HTTP calls should use an explicit client timeout instead of unbounded shortcuts or clients without a Timeout.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_sql_mutation_without_where",
			ShortName:    "sql mutation without where",
			LongName:     "SQL Mutation Without WHERE",
			Description:  "DELETE and UPDATE statements should not run without a WHERE clause unless that behavior is clearly intentional.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_sql_ddl_without_guards",
			ShortName:    "sql ddl without guards",
			LongName:     "SQL DDL Without IF EXISTS Guards",
			Description:  "DROP and CREATE DDL should prefer IF EXISTS or IF NOT EXISTS when idempotent execution matters.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_unbounded_retries",
			ShortName:    "unbounded retries",
			LongName:     "Unbounded Retries",
			Description:  "Retry loops should have a clear bound or termination condition.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_missing_cancellation",
			ShortName:    "missing cancellation",
			LongName:     "Missing Cancellation Propagation",
			Description:  "Outbound work should prefer context-aware APIs instead of dropping cancellation signals.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_background_shutdown",
			ShortName:    "background shutdown",
			LongName:     "Background Tasks Without Shutdown",
			Description:  "Background goroutines should have an observable shutdown or coordination path.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_retry_cancellation_obligation",
			ShortName:    "retry cancellation",
			LongName:     "Retry And Cancellation Obligations",
			Description:  "Retrying external work should preserve cancellation behavior and be covered by targeted retry/cancellation verification.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v2",
		},
		{
			ID:           "reliability_retry_non_idempotent",
			ShortName:    "retry non-idempotent",
			LongName:     "Retry On Non-Idempotent Operations",
			Description:  "Retry loops around insert, update, delete, write, or other non-idempotent sinks should be reviewed carefully.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_partial_failure",
			ShortName:    "partial failure",
			LongName:     "Partial Failure Handling",
			Description:  "Multi-step side-effectful functions should show rollback, compensation, or explicit handling for earlier successful steps.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_failover_poison_gap",
			ShortName:    "failover poison",
			LongName:     "Failover Or Poison Handling Gap",
			Description:  "Queue and worker retry loops should show terminal handling such as dead-letter, poison, or drop semantics.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "reliability_resource_leaks",
			ShortName:    "resource leaks",
			LongName:     "Resource Leak Risk",
			Description:  "Functions should close bodies, files, transactions, and cancel functions when they acquire them.",
			ReviewTypeID: "reliability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_structured_logging",
			ShortName:    "structured logging",
			LongName:     "Missing Structured Logging",
			Description:  "Backend code should avoid unstructured logging patterns when emitting operational signals.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_tracing_external_calls",
			ShortName:    "external call tracing",
			LongName:     "Missing Tracing For External Calls",
			Description:  "Files making outbound calls should show tracing hooks or imports when tracing is part of the codebase.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_missing_metrics",
			ShortName:    "missing metrics",
			LongName:     "Missing Metrics",
			Description:  "Retries, external calls, or background work should expose some metrics signal in the same file or helper path.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_trace_propagation",
			ShortName:    "trace propagation",
			LongName:     "Broken Trace Propagation",
			Description:  "Outbound work in context-aware code should preserve context or tracing helpers instead of dropping them.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_business_metrics",
			ShortName:    "business metrics",
			LongName:     "Missing Business Metrics",
			Description:  "Exported workflows and handlers should emit at least one domain-level metric when they perform meaningful business operations.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "observability_high_cardinality_metrics",
			ShortName:    "high-cardinality metrics",
			LongName:     "High Cardinality Metrics",
			Description:  "Metric labels should avoid raw identifiers, emails, paths, tokens, or query text that explodes cardinality.",
			ReviewTypeID: "observability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_large_units",
			ShortName:    "large units",
			LongName:     "Large Files Or Functions",
			Description:  "Very large files or functions should be treated as low-effort maintainability risks.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_duplicate_code",
			ShortName:    "duplicate code",
			LongName:     "Duplicate Code",
			Description:  "Repeated function bodies or duplicated code blocks are low-effort maintainability smells.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_dead_code",
			ShortName:    "dead code",
			LongName:     "Dead Code Candidates",
			Description:  "Unused private helpers are candidates for dead code and should be reviewed.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_naming",
			ShortName:    "naming issues",
			LongName:     "Naming Issues",
			Description:  "Low-signal names such as single-letter or underscore-heavy identifiers reduce maintainability.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_deep_nesting",
			ShortName:    "deep nesting",
			LongName:     "Deep Nesting",
			Description:  "Deep control-flow nesting is a low-effort maintainability smell worth flattening.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_poor_cohesion",
			ShortName:    "poor cohesion",
			LongName:     "Poor Cohesion",
			Description:  "Files or packages mixing many unrelated responsibility tags should be reviewed for split boundaries.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_concept_leakage",
			ShortName:    "concept leakage",
			LongName:     "Concept Leakage",
			Description:  "Packages should not export transport, storage, or query vocabulary outside the inferred owning layer.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "maintainability_over_abstraction",
			ShortName:    "over-abstraction",
			LongName:     "Over-Abstraction",
			Description:  "Thin one-hop wrappers and interfaces without local policy or semantics should be reviewed for unnecessary indirection.",
			ReviewTypeID: "maintainability",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "quality_gofmt",
			ShortName:    "gofmt",
			LongName:     "Go Formatting",
			Description:  "Changed Go files should remain gofmt-clean.",
			ReviewTypeID: "code_quality",
			Evaluator:    EvaluatorGoFmt,
			Version:      "v1",
		},
		{
			ID:           "quality_readability",
			ShortName:    "readability",
			LongName:     "Code Readability",
			Description:  "Changed code should stay readable, coherent, and free of avoidable complexity or confusing local structure.",
			ReviewTypeID: "code_quality",
			Evaluator:    EvaluatorAIFileReview,
			Version:      "v1",
		},
		{
			ID:           "quality_sql_parseable",
			ShortName:    "sql parseable",
			LongName:     "SQL Syntax Parseability",
			Description:  "SQL files should parse successfully with the resolved dialect parser.",
			ReviewTypeID: "code_quality",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
		{
			ID:           "quality_cql_parseable",
			ShortName:    "cql parseable",
			LongName:     "CQL Syntax Parseability",
			Description:  "CQL files should parse successfully with the configured Cassandra parser.",
			ReviewTypeID: "code_quality",
			Evaluator:    EvaluatorPatternScan,
			Version:      "v1",
		},
	}

	reviewTypes := []ReviewTypeSpec{
		{
			ID:              "architectural",
			Name:            "Architectural",
			Description:     "Reviews architectural boundaries, coupling, and the shape of the change.",
			DefaultActive:   true,
			RuleIDs:         []string{"arch_boundary_clarity", "arch_change_scope", "arch_forbidden_imports", "arch_layer_direction", "arch_cycle_detection", "arch_dto_leakage", "arch_direct_infra_usage", "arch_env_config_access", "arch_global_mutable_state", "arch_boundary_leakage", "arch_context_propagation", "arch_resource_lifecycle", "arch_cross_layer_utils", "arch_dependency_explosion"},
			PrepareGuidance: "Before coding, gather just enough local structure and dependency context to avoid broadening the change surface.",
			CodeGuidance:    "Keep responsibilities localized, prefer the smallest coherent edit, avoid introducing incidental abstractions, keep env/config reads near configuration boundaries, and do not add cross-layer shortcuts.",
		},
		{
			ID:              "security",
			Name:            "Security",
			Description:     "Reviews security-sensitive aspects of the change.",
			DefaultActive:   true,
			RuleIDs:         []string{"security_input_validation", "security_secret_handling", "security_insecure_transport", "security_raw_query_construction", "security_insecure_crypto", "security_unsafe_secret_logging", "security_path_traversal", "security_input_to_sink", "security_missing_validation", "security_missing_authorization", "security_ssrf_patterns", "security_unsafe_deserialization", "security_secret_propagation"},
			PrepareGuidance: "Before coding, identify trust boundaries, external inputs, and any secret-bearing code paths touched by the task.",
			CodeGuidance:    "Do not trust external input by default, avoid introducing or hardcoding secrets, tokens, or weak credential handling, prefer bound query parameters over string-built SQL, and avoid insecure crypto or path handling shortcuts.",
		},
		{
			ID:              "backend_qa",
			Name:            "Backend QA",
			Description:     "Reviews backend behavior, failure handling, and verification coverage.",
			DefaultActive:   true,
			RuleIDs:         []string{"backend_behavior_verification", "backend_error_paths"},
			PrepareGuidance: "Before coding, identify the affected backend package, expected behavior, and the narrowest verification target that should pass after the change.",
			CodeGuidance:    "Keep backend behavior explicit, preserve error handling quality, and leave a credible verification path for the affected package.",
		},
		{
			ID:              "qa",
			Name:            "QA",
			Description:     "Reviews low-effort testing obligations and obvious test smells.",
			DefaultActive:   true,
			RuleIDs:         []string{"qa_missing_tests", "qa_weak_assertions", "qa_sleep_based_tests", "qa_skipped_tests", "qa_no_negative_tests", "qa_sql_change_testing", "qa_precise_test_obligations", "qa_edge_case_obligations", "qa_retry_logic_untested", "qa_concurrency_gaps", "qa_mock_only_integration", "qa_regression_obligations"},
			PrepareGuidance: "Before coding, inspect the nearby package tests and identify which negative path or regression case should accompany the change.",
			CodeGuidance:    "Add or update nearby tests, avoid sleep-based synchronization, keep assertions concrete, and cover at least one negative path when behavior can fail.",
		},
		{
			ID:              "performance",
			Name:            "Performance",
			Description:     "Reviews obvious low-effort performance traps in the changed code.",
			DefaultActive:   true,
			RuleIDs:         []string{"performance_io_in_loops", "performance_blocking_async", "performance_n_plus_one", "performance_excessive_allocations", "performance_logging_hot_paths", "performance_repeated_expensive_work", "performance_cql_allow_filtering", "performance_cql_select_star", "performance_sql_select_star", "performance_lock_plus_io", "performance_lock_contention", "performance_missing_batching", "performance_cache_inefficiency", "performance_memory_growth", "performance_retry_amplification"},
			PrepareGuidance: "Before coding, identify repeated work in loop bodies and watch for filesystem or network calls that scale linearly with input size.",
			CodeGuidance:    "Keep filesystem and network I/O out of tight loops, avoid repeated expensive work in loop bodies, and treat goroutine blocking or query-per-item behavior as a smell.",
		},
		{
			ID:              "reliability",
			Name:            "Reliability",
			Description:     "Reviews timeout discipline and other low-effort reliability hazards.",
			DefaultActive:   true,
			RuleIDs:         []string{"reliability_missing_timeouts", "reliability_unbounded_retries", "reliability_missing_cancellation", "reliability_background_shutdown", "reliability_sql_mutation_without_where", "reliability_sql_ddl_without_guards", "reliability_retry_cancellation_obligation", "reliability_retry_non_idempotent", "reliability_partial_failure", "reliability_failover_poison_gap", "reliability_resource_leaks"},
			PrepareGuidance: "Before coding, identify outbound calls and confirm which timeout and cancellation path should bound them.",
			CodeGuidance:    "Use explicit timeouts for outbound work, preserve cancellation propagation, bound retry loops, and ensure background work has a shutdown path.",
		},
		{
			ID:              "observability",
			Name:            "Observability",
			Description:     "Reviews low-effort observability gaps around logs, traces, and metrics.",
			DefaultActive:   true,
			RuleIDs:         []string{"observability_structured_logging", "observability_tracing_external_calls", "observability_missing_metrics", "observability_trace_propagation", "observability_business_metrics", "observability_high_cardinality_metrics"},
			PrepareGuidance: "Before coding, identify which logs, traces, or metrics already exist around the touched operational path.",
			CodeGuidance:    "Prefer structured operational signals, preserve tracing on outbound calls, and keep retries or background work measurable.",
		},
		{
			ID:              "maintainability",
			Name:            "Maintainability",
			Description:     "Reviews low-effort maintainability smells in local code structure.",
			DefaultActive:   true,
			RuleIDs:         []string{"maintainability_large_units", "maintainability_duplicate_code", "maintainability_dead_code", "maintainability_naming", "maintainability_deep_nesting", "maintainability_poor_cohesion", "maintainability_concept_leakage", "maintainability_over_abstraction"},
			PrepareGuidance: "Before coding, note local complexity hotspots so the change does not make them worse.",
			CodeGuidance:    "Keep files and functions reasonably small, avoid duplicate or dead code, use clear names, and flatten deep nesting where practical.",
		},
		{
			ID:              "code_quality",
			Name:            "Code Quality",
			Description:     "Reviews formatting, readability, and local code quality.",
			DefaultActive:   true,
			RuleIDs:         []string{"quality_gofmt", "quality_readability", "quality_sql_parseable", "quality_cql_parseable"},
			PrepareGuidance: "Before coding, read enough local code to preserve existing style and avoid unnecessary complexity.",
			CodeGuidance:    "Prefer clear, direct code; keep formatting clean; and avoid introducing avoidable complexity in the touched files.",
		},
	}

	out := Catalog{
		reviewTypes: make(map[string]ReviewTypeSpec, len(reviewTypes)),
		rules:       make(map[string]RuleSpec, len(rules)),
	}
	for _, rt := range reviewTypes {
		out.reviewTypes[rt.ID] = rt
	}
	for _, rule := range rules {
		out.rules[rule.ID] = rule
	}
	return out
}

func (c Catalog) ReviewType(id string) (ReviewTypeSpec, bool) {
	rt, ok := c.reviewTypes[id]
	return rt, ok
}

func (c Catalog) ReviewTypeIDs() []string {
	ids := make([]string, 0, len(c.reviewTypes))
	for id := range c.reviewTypes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (c Catalog) OverrideTemplate(id string) (string, error) {
	rt, ok := c.reviewTypes[id]
	if !ok {
		return "", fmt.Errorf("unknown review type: %s", id)
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("id = %q\n", rt.ID))
	b.WriteString("# active = true\n")
	b.WriteString("# enable_rules = []\n")
	b.WriteString("# disable_rules = []\n\n")
	b.WriteString("[guidance]\n")
	b.WriteString(fmt.Sprintf("# prepare = %q\n", rt.PrepareGuidance))
	b.WriteString(fmt.Sprintf("# code = %q\n", rt.CodeGuidance))
	return b.String(), nil
}

func (c Catalog) Resolve(homeDir, cwd string) (*ActiveSet, error) {
	overrides, err := loadOverrides(homeDir, cwd)
	if err != nil {
		return nil, err
	}

	typeIDs := make([]string, 0, len(c.reviewTypes))
	for id := range c.reviewTypes {
		typeIDs = append(typeIDs, id)
	}
	sort.Strings(typeIDs)

	active := &ActiveSet{}
	var hashParts []string
	for _, id := range typeIDs {
		base := c.reviewTypes[id]
		merged := EffectiveReviewType{
			ID:              base.ID,
			Name:            base.Name,
			Description:     base.Description,
			Active:          base.DefaultActive,
			PrepareGuidance: base.PrepareGuidance,
			CodeGuidance:    base.CodeGuidance,
		}
		ruleIDs := append([]string(nil), base.RuleIDs...)

		for _, override := range overrides[id] {
			if override.Active != nil {
				merged.Active = *override.Active
			}
			if override.Guidance.Prepare != "" {
				merged.PrepareGuidance = override.Guidance.Prepare
			}
			if override.Guidance.Code != "" {
				merged.CodeGuidance = override.Guidance.Code
			}
			ruleIDs = mergeRuleIDs(ruleIDs, override.EnableRules, override.DisableRules)
		}

		for _, ruleID := range ruleIDs {
			rule, ok := c.rules[ruleID]
			if !ok {
				continue
			}
			merged.Rules = append(merged.Rules, rule)
		}
		if !merged.Active || len(merged.Rules) == 0 {
			continue
		}
		active.Types = append(active.Types, merged)
		hashParts = append(hashParts, fmt.Sprintf("%s|%s|%s|%s", merged.ID, joinedRuleIDs(merged.Rules), merged.PrepareGuidance, merged.CodeGuidance))
	}
	active.ConfigHash = hashStrings(hashParts...)
	return active, nil
}

func joinedRuleIDs(rules []RuleSpec) string {
	ids := make([]string, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	return strings.Join(ids, ",")
}

func mergeRuleIDs(base, enable, disable []string) []string {
	seen := make(map[string]struct{}, len(base))
	out := make([]string, 0, len(base)+len(enable))
	disabled := make(map[string]struct{}, len(disable))
	for _, id := range disable {
		disabled[id] = struct{}{}
	}
	for _, id := range base {
		if _, skip := disabled[id]; skip {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range enable {
		if _, skip := disabled[id]; skip {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func loadOverrides(homeDir, cwd string) (map[string][]ReviewTypeOverride, error) {
	paths := []string{
		filepath.Join(homeDir, ".juju", "review_types"),
		filepath.Join(cwd, ".juju", "review_types"),
	}
	out := make(map[string][]ReviewTypeOverride)
	for _, dir := range paths {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read review type dir %s: %w", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".toml" {
				continue
			}
			var override ReviewTypeOverride
			path := filepath.Join(dir, entry.Name())
			if _, err := toml.DecodeFile(path, &override); err != nil {
				return nil, fmt.Errorf("decode review type override %s: %w", path, err)
			}
			if override.ID == "" {
				override.ID = strings.TrimSuffix(entry.Name(), ".toml")
			}
			out[override.ID] = append(out[override.ID], override)
		}
	}
	return out, nil
}

func hashStrings(parts ...string) string {
	h := sha1.New()
	for _, part := range parts {
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
