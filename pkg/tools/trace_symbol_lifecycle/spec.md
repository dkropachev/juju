# Trace Symbol Lifecycle Tool Spec

The tool traces the lifecycle of a symbol or class and returns structured findings.

- Inputs: required `symbol`
- Required behavior: reject missing `symbol`, call the injected runner once, and serialize the composite result
- Success output: JSON-encoded `domain.CompositeResult`
- Failure output: Juju error tool output with a readable cause
- Constraint: keep findings and artifact references machine-readable

