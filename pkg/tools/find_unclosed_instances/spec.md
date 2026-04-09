# Find Unclosed Instances Tool Spec

The tool finds likely locations where instances of a class are created but not closed correctly.

- Inputs: required `class_name`
- Required behavior: reject missing `class_name`, call the injected runner once, and return a structured composite result
- Success output: JSON-encoded `domain.CompositeResult`
- Failure output: Juju error tool output with the validation or runner error
- Constraint: keep the response structured so downstream tooling can inspect findings and artifacts

