package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/provider"
	toolproxyruntime "github.com/dkropachev/juju/pkg/runtime/toolproxy"
	"github.com/dkropachev/juju/pkg/tools"
	"github.com/dkropachev/juju/pkg/tools/programapi"
)

type toolAPIProgramEnvelope struct {
	Summary string      `json:"summary,omitempty"`
	Result  interface{} `json:"result,omitempty"`
}

func (a *App) runToolAPIProgramFallback(ctx context.Context, req toolproxyruntime.ProgramFallbackRequest) (*toolproxyruntime.ProgramFallbackResult, error) {
	if a == nil || a.prov == nil || req.Request == nil || req.Diagnostics == nil {
		return nil, nil
	}
	attempt := tools.ProgramAttempt{
		ToolName:   "tool_proxy",
		AllowWrite: req.AllowWrite,
	}
	if data, err := json.Marshal(req.Input); err == nil {
		attempt.Input = data
	}
	if data, err := json.Marshal(req.Request); err == nil {
		attempt.Request = data
	}
	if data, err := json.Marshal(req.Diagnostics); err == nil {
		attempt.Diagnostics = data
	}
	source, err := a.generateToolAPIProgram(ctx, req)
	if err != nil {
		attempt.Outcome = tools.ProgramAttemptModelFailed
		attempt.Error = err.Error()
		a.recordToolAPIProgramAttempt(attempt)
		return nil, err
	}
	attempt.Source = source
	if err := validateGeneratedProgram(source); err != nil {
		attempt.Outcome = tools.ProgramAttemptRejectedImport
		attempt.Error = err.Error()
		a.recordToolAPIProgramAttempt(attempt)
		return nil, err
	}

	moduleDir, err := a.writeToolAPIProgramModule(source)
	if err != nil {
		attempt.Outcome = tools.ProgramAttemptRuntimeFailed
		attempt.Error = err.Error()
		a.recordToolAPIProgramAttempt(attempt)
		return nil, err
	}
	attempt.ModuleDir = moduleDir
	output, runErr := a.executeToolAPIProgram(ctx, moduleDir, req.AllowWrite)
	if runErr != nil {
		attempt.Outcome = tools.ProgramAttemptRuntimeFailed
		attempt.Error = runErr.Error()
		a.recordToolAPIProgramAttempt(attempt)
		return nil, runErr
	}
	if data, err := json.Marshal(output); err == nil {
		attempt.Result = data
	}

	payload := map[string]interface{}{
		"engine": "tool_api_program",
		"result": output.Result,
	}
	summary := strings.TrimSpace(output.Summary)
	if summary == "" {
		summary = "resolved by synthesized go program using known tool APIs"
	}
	payload["summary"] = summary
	attempt.Outcome = tools.ProgramAttemptValidated
	attempt.Summary = summary
	a.recordToolAPIProgramAttempt(attempt)

	var evidence []toolproxyruntime.Evidence
	if a.artifactStore != nil {
		if ref, err := a.artifactStore.PutText(a.conversation.ID, "tool-api-program", map[string]string{
			"tool": "tool_proxy",
			"kind": "generated_source",
		}, source); err == nil {
			evidence = append(evidence, toolproxyruntime.Evidence{
				Kind:     "program_source",
				Label:    "Generated Go fallback program",
				Location: moduleDir,
				Artifact: &ref,
			})
		}
	}
	if len(evidence) == 0 {
		evidence = append(evidence, toolproxyruntime.Evidence{
			Kind:     "program_source",
			Label:    "Generated Go fallback program",
			Location: moduleDir,
		})
	}

	return &toolproxyruntime.ProgramFallbackResult{
		Payload:  payload,
		Evidence: evidence,
		Summary:  summary,
	}, nil
}

func (a *App) recordToolAPIProgramAttempt(attempt tools.ProgramAttempt) {
	if a == nil || a.programStore == nil {
		return
	}
	_ = a.programStore.Record(attempt)
}

func (a *App) generateToolAPIProgram(ctx context.Context, req toolproxyruntime.ProgramFallbackRequest) (string, error) {
	domainCtx := &domain.Context{}
	domainCtx.AppendSystemMessage(`You are Juju's Go tool-api fallback generator.
Output ONLY Go code for package main.
Use only standard-library imports plus "` + programapi.MainImportPath() + `".
Do not use os/exec, net/http, or syscall directly.
The program must call toolapi.New() and finish with toolapi.Emit(...).`)
	domainCtx.AppendUserMessage(buildToolAPIProgramPrompt(req))
	msg, err := collectToolAPIProgramCompletion(ctx, a.prov, domainCtx)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(msg), nil
}

func buildToolAPIProgramPrompt(req toolproxyruntime.ProgramFallbackRequest) string {
	diagJSON, _ := json.MarshalIndent(req.Diagnostics, "", "  ")
	inputJSON, _ := json.MarshalIndent(req.Input, "", "  ")
	requestJSON, _ := json.MarshalIndent(req.Request, "", "  ")
	var b strings.Builder
	b.WriteString("Satisfy this failed tool_proxy request by composing the known Go helper API.\n")
	b.WriteString("Return code only.\n\n")
	b.WriteString("Helper API:\n")
	b.WriteString(programapi.APIDoc())
	b.WriteString("\n\nAllow writes: ")
	b.WriteString(fmt.Sprintf("%t", req.AllowWrite))
	b.WriteString("\n\nOriginal input:\n")
	b.Write(inputJSON)
	b.WriteString("\n\nNormalized request:\n")
	b.Write(requestJSON)
	b.WriteString("\n\nDiagnostics:\n")
	b.Write(diagJSON)
	b.WriteString("\n\nRequirements:\n")
	b.WriteString("- Build the smallest possible program.\n")
	b.WriteString("- Use helper APIs instead of direct shell/network/process imports.\n")
	b.WriteString("- Emit a JSON object with keys summary and result.\n")
	b.WriteString(`- Use import "` + programapi.MainImportPath() + `".`)
	return b.String()
}

func collectToolAPIProgramCompletion(ctx context.Context, prov interface {
	ChatStream(ctx context.Context, domainCtx *domain.Context) (<-chan provider.ChatCompletionMessage, <-chan error)
}, domainCtx *domain.Context) (string, error) {
	msgCh, errCh := prov.ChatStream(ctx, domainCtx)
	var b strings.Builder
	for msg := range msgCh {
		if msg.Content != "" {
			b.WriteString(msg.Content)
		}
	}
	if err := <-errCh; err != nil {
		return "", err
	}
	return b.String(), nil
}

func validateGeneratedProgram(source string) error {
	if strings.TrimSpace(source) == "" {
		return fmt.Errorf("generated program is empty")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", source, parser.ImportsOnly)
	if err != nil {
		return fmt.Errorf("parse generated program: %w", err)
	}
	if file.Name == nil || file.Name.Name != "main" {
		return fmt.Errorf("generated program must use package main")
	}
	allowed := map[string]struct{}{
		programapi.MainImportPath(): {},
		"context":                   {},
		"encoding/json":             {},
		"errors":                    {},
		"fmt":                       {},
		"path/filepath":             {},
		"regexp":                    {},
		"sort":                      {},
		"strconv":                   {},
		"strings":                   {},
		"time":                      {},
	}
	for _, imp := range file.Imports {
		pathValue := strings.Trim(imp.Path.Value, `"`)
		if _, ok := allowed[pathValue]; ok {
			continue
		}
		return fmt.Errorf("generated program imports disallowed package %q", pathValue)
	}
	if !strings.Contains(source, "toolapi.New()") || !strings.Contains(source, "toolapi.Emit(") {
		return fmt.Errorf("generated program must call toolapi.New() and toolapi.Emit(...)")
	}
	return nil
}

func (a *App) writeToolAPIProgramModule(source string) (string, error) {
	baseDir := filepath.Join(a.env.HomeDir, ".juju", "tool_api_programs")
	if strings.TrimSpace(a.config.SessionDir) != "" {
		baseDir = filepath.Join(a.config.SessionDir, "tool_api_programs")
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", fmt.Errorf("create program fallback dir: %w", err)
	}
	dir, err := os.MkdirTemp(baseDir, "run-*")
	if err != nil {
		return "", fmt.Errorf("create program fallback temp dir: %w", err)
	}
	for rel, content := range programapi.ModuleFiles() {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source+"\n"), 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

func (a *App) executeToolAPIProgram(ctx context.Context, moduleDir string, allowWrite bool) (*toolAPIProgramEnvelope, error) {
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "go", "run", ".")
	cmd.Dir = moduleDir
	cmd.Env = append(os.Environ(),
		"JUJU_TOOLAPI_CWD="+a.env.CWD,
		"JUJU_TOOLAPI_ALLOW_WRITE="+fmt.Sprintf("%t", allowWrite),
		"JUJU_TOOLAPI_SHELL="+a.env.Shell,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("run generated tool api program: %s", strings.TrimSpace(string(out)))
	}
	var envelope toolAPIProgramEnvelope
	if err := json.Unmarshal(out, &envelope); err != nil {
		return nil, fmt.Errorf("decode generated tool api result: %w", err)
	}
	return &envelope, nil
}
