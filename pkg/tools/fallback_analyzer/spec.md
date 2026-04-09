# Fallback Analyzer Tool Spec

The fallback analyzer inspects persisted `tool_proxy` failures and fallback attempts.

- Inputs: optional filters for scope, scope value, limit, status, area, layer, trigger, and outcome
- Required behavior: preserve schema compatibility and forward the parsed input to the injected runner
- Success output: return the runner's tool output unchanged
- Failure output: return Juju error tool output with a readable cause
- Constraint: keep the tool focused on diagnosing proxy failures, not general repository analysis

