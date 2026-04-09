# Artifact Tool Spec

The artifact tool reads previously stored artifact handles and returns bounded content.

- Inputs: `handle`, optional `mode`, optional `head_lines`, optional `tail_lines`
- Required behavior: reject invalid JSON input, preserve the declared schema, and delegate reads through the injected reader
- Success output: return the reader's `domain.ToolOutput` unchanged
- Failure output: return Juju error tool output with a readable cause
- Constraint: keep artifact access compact; do not inline large raw payloads unnecessarily

