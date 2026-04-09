# Repository Guidelines

## Project Structure & Module Organization
`cmd/juju` contains the main CLI entrypoint and subcommand wiring. `cmd/analyze_tools` holds a secondary executable for tool analysis. Core packages live under `pkg/`: `pkg/cli` for terminal UX, `pkg/config` for provider and account settings, `pkg/runtime` for tool backends (`git`, `github`, `shell`, `web`, etc.), `pkg/review` for analysis logic, `pkg/tools` for higher-level tool adapters, and `pkg/domain` for shared session/state models. Docs live in `docs/`. Keep large fixture data isolated; benchmark fixtures already live under `pkg/tools/ide/benchmark/fixtures`.

## Build, Test, and Development Commands
Use the `Makefile` first:

- `make build` builds `./juju` from `./cmd/juju`.
- `make build-and-install` installs the binary to `~/.local/bin`.
- `make test` runs the safe default behavioral harness via `validate_ux.sh`.
- `make test-compare` runs comparison tests and expects a reference `juju` binary in `PATH`.
- `make test-all` runs both behavioral and comparison suites.
- `go test ./...` runs package unit tests.
- `go vet ./...` checks for common Go issues.

## Coding Style & Naming Conventions
Write idiomatic Go and keep packages focused. Always run `gofmt` on changed Go files; there is no custom formatter config in this repo, so standard Go formatting and tab indentation apply. Use lowercase package names, `CamelCase` for exported identifiers, and keep command glue in `cmd/` thin by moving reusable logic into `pkg/`. Prefer descriptive file names such as `service.go`, `service_test.go`, or `repo_onboarding_cli.go`.

## Testing Guidelines
Place tests next to the code they cover using `*_test.go` and `TestXxx` names. Table-driven tests are common here and should be the default for parser, CLI, and runtime behavior. Add regression coverage for error paths, cancellation/retry behavior, and command output changes. For CLI or UX changes, run `make test`; for package logic, at minimum run `go test ./...` on the affected area.

## Commit & Pull Request Guidelines
Recent history includes a few terse WIP commits (`1`, `2`) plus clearer subjects like `Add terminal markdown rendering for LLM output and banner`. Prefer the clearer style: short, imperative summaries that explain the user-visible change. Keep pull requests scoped, describe behavior changes, list validation performed, and include terminal screenshots or sample output when CLI rendering changes. Link related issues or tasks when applicable.

## Security & Configuration Tips
Do not commit provider credentials, debug logs, or local session artifacts. Use flags or environment variables such as `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `JUJU_MODEL`, and `JUJU_DEBUG_LOG` for local configuration.
