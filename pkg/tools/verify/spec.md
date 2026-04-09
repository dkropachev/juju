# Verify Tool Spec

The verify tool runs targeted verification on files, expected strings, expected symbols, verification targets, and artifact handles.

- Inputs: optional `target_file`, `verification_targets`, `artifact_handles`, `expected_strings`, and `expected_symbols`
- Required behavior: preserve schema compatibility, parse JSON input, and serialize the composite verification result
- Success output: JSON-encoded `domain.CompositeResult`
- Failure output: Juju error tool output with a readable cause
- Constraint: keep verification output structured and stable so follow-up logic can inspect checks and evidence

