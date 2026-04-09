# Review CLI

## Direct analysis commands

```bash
juju analyze-file path/to/file.go
juju analyze-file path/to/file.go --provider openai --model gpt-5.4-mini
juju analyze-module pkg/service --provider anthropic --model claude-haiku-4-5-20251001
juju analyze-symbol pkg/service WrapClient
juju pack-context --task "update wrapper usage" path/to/file.go --budget 12
juju verify-patch changes.diff
```

All commands emit JSON to stdout.

## Analytics config and evaluation

```bash
juju analytics show --repo .
juju analytics set --provider openai --model gpt-5.4-mini
juju analytics set --repo . --kind analyze-file --provider anthropic --model claude-haiku-4-5-20251001
juju analytics models --repo . --kind analyze-file
juju analytics eval run --mode repo --repo . \
  --left-provider openai --left-model gpt-5.4-mini \
  --right-provider anthropic --right-model claude-haiku-4-5-20251001
juju analytics eval list --repo .
juju analytics eval show <benchmark-id>
```

## Review commands inside the interactive CLI

- `/review run`
- `/review patch <diff-file>`
- `/review last`
- `/review types`
- `/review cache`
- `/review spend`
