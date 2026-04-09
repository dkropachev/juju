# Automated Code Review Framework

## Overview
This document defines a unified framework for automated code review across:
- Architecture
- Security
- QA (Testing)
- Performance
- Reliability
- Observability
- Maintainability

Each section is divided into:
- Low (easy, high ROI)
- Medium (requires semantic analysis)
- Hard (advanced, heuristic/AI)

---

# 1. Architecture

## Low
- Forbidden imports between layers
- Dependency direction rules
- Cycle detection
- DTO leakage across layers
- Direct DB/HTTP usage outside adapters
- Env/config access outside config module
- Global mutable state detection

## Medium
- Boundary leakage of types
- Context propagation
- Resource lifecycle rules
- Lock misuse across layers
- Cross-layer shortcuts via utils
- Dependency explosion detection

## Hard
- Mixed responsibility detection
- Domain boundary correctness
- Abstraction quality
- Architectural drift
- Hidden coupling

---

# 2. Security

## Low
- Hardcoded secrets
- Insecure crypto usage
- TLS verification disabled
- Raw query construction
- Unsafe logging of secrets
- Path traversal patterns

## Medium
- Taint tracking (input → sink)
- Missing validation
- Missing authorization
- SSRF patterns
- Unsafe deserialization
- Secret propagation

## Hard
- IDOR detection
- Auth model correctness
- Business logic abuse
- Multi-step exploit chains
- Threat model validation

---

# 3. QA (Testing)

## Low
- Missing tests for new code
- Weak assertions
- Sleep-based tests
- Skipped tests
- No negative tests

## Medium
- Missing edge-case coverage
- Retry logic untested
- Concurrency gaps
- Mock-only coverage for integrations
- Missing regression tests

## Hard
- Test quality vs real behavior
- Coverage usefulness
- Flakiness detection
- Scenario completeness
- Real-world risk coverage

---

# 4. Performance

## Low
- IO inside loops
- Blocking calls in async paths
- N+1 queries
- Excessive allocations
- Logging in hot paths

## Medium
- Lock contention
- Missing batching
- Cache inefficiency
- Memory growth risks
- Retry amplification

## Hard
- Latency budget issues
- Contention under load
- Tail latency amplification
- Algorithmic inefficiencies
- GC pressure

---

# 5. Reliability

## Low
- Missing timeouts
- Unbounded retries
- Missing cancellation
- Background tasks without shutdown

## Medium
- Retry on non-idempotent ops
- Partial failure handling
- Failover gaps
- Resource leaks

## Hard
- Cascading failure risks
- Recovery correctness
- Consistency under failure
- Distributed system edge cases

---

# 6. Observability

## Low
- Missing structured logging
- No tracing for external calls
- Missing metrics

## Medium
- Broken trace propagation
- Missing business metrics
- High cardinality metrics

## Hard
- Debuggability under incidents
- Signal-to-noise optimization
- Observability completeness

---

# 7. Maintainability

## Low
- Large files/functions
- Duplicate code
- Dead code
- Naming issues

## Medium
- Poor cohesion
- Concept leakage
- Over-abstraction

## Hard
- Evolution complexity
- Developer cognitive load
- Long-term design health

---

# Output Model

## Hard Violations
- Deterministic rule failures

## Derived Facts
- Extracted behaviors (IO, concurrency, logging)

## Heuristic Findings
- Suspicious patterns

## Evidence
- File, line, call chain, explanation

---

# Mental Model

Performance & correctness =

cost × frequency × concurrency
