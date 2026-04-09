# Tool Proxy Spec

The tool proxy is Juju's universal retrieval-backed tool that normalizes requests, selects the best runtime adapter capability, and returns a structured JSON envelope.

- Inputs: normalized request fields (`area`, `action`, `where`, `what`, `return`, constraints, guard) plus optional free-form `query`
- Required behavior: preserve the declared JSON schema and return a JSON response envelope from the runtime proxy service
- Success output: a structured response with status, adapter, capability, request, result, evidence, and diagnostics
- Failure output: Juju error tool output when input parsing, runner execution, or response marshaling fails
- Required behavior: when routing produces `no_match`, the runtime may resolve the request with a synthesized Go program that uses the approved tool API helper surface, but the outer JSON envelope must stay stable
- Constraint: preserve fallback-attempt telemetry embedded in diagnostics so failures remain analyzable later
- Constraint: keep the tool output stable because the outer model consumes the envelope directly
