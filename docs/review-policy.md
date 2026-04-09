# Review Policy

Repo-local policy file:

` .juju/review-policy.yaml `

## Example

```yaml
version: 1

layers:
  - name: service
    may_import: [domain]

banned_imports:
  - package: net/http
    allowed_in: [transport]

security:
  banned_apis:
    - fmt.Printf
  validation_helpers:
    - ValidateRequest
  auth_helpers:
    - Authorize

qa:
  require_tests_for:
    - public_api_changes

performance:
  hot_path_tags:
    - handler
  dependency_fanout_threshold: 6
  layer_span_threshold: 3
  batch_helpers:
    - BatchWrite
  cache_helpers:
    - LookupCached

architecture:
  context_wrappers:
    - DoWithContext
  resource_openers:
    - AcquireLease
  resource_closers:
    - ReleaseLease
  utility_packages:
    - pkg/shared

observability:
  business_metric_prefixes:
    - payments_
  trace_helpers:
    - StartSpan

wrappers:
  - ClientWrapper
```

## Current behavior

- The policy file is optional.
- Invalid policy files fail loading for that repo.
- Policy-derived constraints are surfaced through analysis APIs.
- Policy wrappers are recommended patterns for file/module/symbol analysis.
- Medium-rule helpers and thresholds are optional; built-in heuristics remain active when they are absent.
