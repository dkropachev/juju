# IDE Tool Spec

The IDE tool provides type-aware code intelligence across multiple languages.

- Inputs: mode-specific JSON arguments defined by the tool schema
- Required behavior: validate mode-specific required fields before investigation starts
- Success output: JSON-encoded result with summaries, references, chains, edits, or diagnostics depending on mode
- Failure output: Juju error tool output for invalid input, investigator failures, or oversized results
- Constraint: preserve size-budget protection and fallback suggestions for large responses
- Constraint: keep schema and mode validation aligned

