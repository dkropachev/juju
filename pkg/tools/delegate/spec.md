# Delegate Tool Spec

The delegate package exposes the `investigate` and `implement` tools. Both forward a prompt to a nested Juju worker and return a structured composite result.

- Inputs: `prompt` with aliases accepted from `task`, `request`, or `query`
- Required behavior: require a non-empty prompt, preserve tool-specific naming, and return a JSON composite envelope
- Success output: include conversation metadata, summary, plan/check/findings fields, and artifacts when present
- Failure output: return Juju error tool output and keep execution stats accurate
- Constraint: changes to shared parsing or formatting must keep both runtime tool names working

