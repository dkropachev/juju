package programapi

const moduleName = "jujutoolapiprog"

// ModuleName returns the generated module name used for program fallback workers.
func ModuleName() string {
	return moduleName
}

// MainImportPath returns the import path that generated programs must use.
func MainImportPath() string {
	return moduleName + "/toolapi"
}

// APIDoc returns the stable helper surface available to synthesized Go programs.
func APIDoc() string {
	return `Write a standalone Go program using only standard-library imports plus "` + MainImportPath() + `".

Use:

    api := toolapi.New()

Available methods:

    api.ReadFile(path string, startLine, endLine int) (string, error)
    api.WriteFile(path, content string, overwrite bool) error
    api.PatchFile(path, oldString, newString string, replaceAll bool) error
    api.Search(root, pattern string, limit int) ([]toolapi.Match, error)
    api.Git(args ...string) (toolapi.CommandResult, error)
    api.Shell(command string) (toolapi.CommandResult, error)
    api.Fetch(rawURL string) (string, error)
    api.GitHub(apiPath string) (map[string]any, error)
    toolapi.Emit(value any) error

Rules:
- Output ONLY Go code for package main.
- Do not import os/exec, net/http, or syscall directly.
- Use the helper API for filesystem, git, shell, web, and GitHub actions.
- Finish by calling toolapi.Emit(...) with a JSON-serializable result.`
}

// ModuleFiles returns the scaffold files written into the generated temp module.
func ModuleFiles() map[string]string {
	return map[string]string{
		"go.mod": `module ` + moduleName + `

go 1.25.0
`,
		"toolapi/toolapi.go": toolAPISource,
	}
}

const toolAPISource = `package toolapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Client struct {
	cwd        string
	allowWrite bool
	shell      string
	httpClient *http.Client
}

type Match struct {
	Path string ` + "`json:\"path\"`" + `
	Line int    ` + "`json:\"line\"`" + `
	Text string ` + "`json:\"text\"`" + `
}

type CommandResult struct {
	Stdout   string ` + "`json:\"stdout\"`" + `
	Stderr   string ` + "`json:\"stderr\"`" + `
	ExitCode int    ` + "`json:\"exit_code\"`" + `
}

func New() *Client {
	cwd := strings.TrimSpace(os.Getenv("JUJU_TOOLAPI_CWD"))
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	shell := strings.TrimSpace(os.Getenv("JUJU_TOOLAPI_SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	return &Client{
		cwd:        cwd,
		allowWrite: strings.EqualFold(strings.TrimSpace(os.Getenv("JUJU_TOOLAPI_ALLOW_WRITE")), "true"),
		shell:      shell,
		httpClient: &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) ReadFile(path string, startLine, endLine int) (string, error) {
	abs, err := c.resolvePath(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if startLine <= 0 && endLine <= 0 {
		return string(data), nil
	}
	lines := strings.Split(string(data), "\n")
	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = len(lines)
	}
	if startLine > len(lines) || startLine > endLine {
		return "", nil
	}
	return strings.Join(lines[startLine-1:endLine], "\n"), nil
}

func (c *Client) WriteFile(path, content string, overwrite bool) error {
	if !c.allowWrite {
		return fmt.Errorf("write operations are not allowed")
	}
	abs, err := c.resolvePath(path)
	if err != nil {
		return err
	}
	if !overwrite {
		if _, err := os.Stat(abs); err == nil {
			return fmt.Errorf("file already exists: %s", abs)
		}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	return os.WriteFile(abs, []byte(content), 0o644)
}

func (c *Client) PatchFile(path, oldString, newString string, replaceAll bool) error {
	if !c.allowWrite {
		return fmt.Errorf("write operations are not allowed")
	}
	abs, err := c.resolvePath(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	content := string(data)
	if !strings.Contains(content, oldString) {
		return fmt.Errorf("old string not found in %s", abs)
	}
	if replaceAll {
		content = strings.ReplaceAll(content, oldString, newString)
	} else {
		content = strings.Replace(content, oldString, newString, 1)
	}
	return os.WriteFile(abs, []byte(content), 0o644)
}

func (c *Client) Search(root, pattern string, limit int) ([]Match, error) {
	abs, err := c.resolvePath(root)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	var out []Match
	walkErr := filepath.Walk(abs, func(current string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(current)
		if err != nil {
			return nil
		}
		for idx, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				out = append(out, Match{Path: current, Line: idx + 1, Text: line})
				if len(out) >= limit {
					return io.EOF
				}
			}
		}
		return nil
	})
	if walkErr != nil && walkErr != io.EOF {
		return nil, walkErr
	}
	return out, nil
}

func (c *Client) Git(args ...string) (CommandResult, error) {
	return c.runInDir(c.cwd, "git", args...)
}

func (c *Client) Shell(command string) (CommandResult, error) {
	return c.runInDir(c.cwd, c.shell, "-c", command)
}

func (c *Client) Fetch(rawURL string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "juju-toolapi-program")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("request failed: %s", resp.Status)
	}
	return string(body), nil
}

func (c *Client) GitHub(apiPath string) (map[string]any, error) {
	endpoint := strings.TrimSpace(apiPath)
	if endpoint == "" {
		return nil, fmt.Errorf("api path is required")
	}
	if !strings.HasPrefix(endpoint, "/") {
		endpoint = "/" + endpoint
	}
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com"+endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "juju-toolapi-program")
	if token := firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("github request failed: %s", strings.TrimSpace(string(body)))
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func Emit(value any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func (c *Client) resolvePath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("path is required")
	}
	if filepath.IsAbs(value) {
		return value, nil
	}
	return filepath.Join(c.cwd, value), nil
}

func (c *Client) runInDir(dir, name string, args ...string) (CommandResult, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := CommandResult{
		Stdout: strings.TrimSpace(stdout.String()),
		Stderr: strings.TrimSpace(stderr.String()),
	}
	if err == nil {
		return out, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		out.ExitCode = exitErr.ExitCode()
		return out, fmt.Errorf("%s %s failed: %s", name, strings.Join(args, " "), out.Stderr)
	}
	out.ExitCode = -1
	return out, err
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
`
