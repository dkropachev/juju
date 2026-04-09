# Tools Lifecycle CLI

Juju now exposes a managed-tool lifecycle under the `tools` subcommand.

## Core Commands

`juju tools list`
- Lists all managed tools.
- Shows package, spec status, structure validation summary, and whether diagnosis is supported.

`juju tools show <tool>`
- Prints managed-tool metadata for one tool.
- Includes package, spec path, unit/integration harnesses, repair hints, and allowed repair globs.

`juju tools test <tool>`
- Runs the declared validation harness for the tool.
- Refuses to continue when strict structure validation fails.

`juju tools diagnose <tool>`
- Runs structure validation plus the declared test harness.
- Includes recent managed-tool failures.
- For `tool_proxy`, also summarizes recent synthesized `tool_api_program` attempts.

## Repair Commands

`juju tools repair <tool>`
- Creates an isolated git worktree rooted at `HEAD`.
- Builds a diagnosis bundle and asks the configured model for structured file edits.
- Applies only edits that stay within the tool's allowed repair globs.
- Re-validates structure and reruns the declared harness before marking the attempt `validated`.

Key flags:
- `--repo <path>`
- `--session-dir <dir>`
- `--failure <id>`
- `--with-integration`
- `--provider`, `--api-key`, `--base-url`, `--model`

The active working tree is not modified directly. A successful repair leaves a validated worktree path for inspection.

`juju tools repairs [<tool>]`
- Lists persisted repair attempts.
- Supports filtering by `--failure` and `--outcome`.

`juju tools repairs show <id>`
- Shows one persisted repair attempt in detail.
- Includes source failure IDs, prompt hash, structure-before/after summaries, changed files, and test runs.

## Failure and Fallback Inspection

`juju tools failures [<tool>]`
- Lists recent managed-tool failures captured during normal execution.

`juju tools fallback-programs`
- Lists persisted synthesized `tool_api_program` attempts triggered from `tool_proxy`.
- Supports filtering by `--tool`, `--outcome`, and `--allow-write`.

`juju tools fallback-programs show <id>`
- Shows one synthesized program attempt in detail.
- Includes input, normalized request, diagnostics, result payload, allow-write flag, module directory, and generated source.

## Safety Model

- Managed tools must pass strict structure validation before and after repair.
- Repair writes are restricted to the tool's declared repair globs.
- Synthesized fallback programs run in isolated temp modules against the approved helper API surface.
- Both repair attempts and synthesized fallback programs are persisted for later inspection.
