package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dkropachev/juju/pkg/tools/programapi"
)

func TestExecuteToolAPIProgram(t *testing.T) {
	cfg := testConfig(t)
	app := NewApp(cfg)
	root := t.TempDir()
	app.env.CWD = root
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("hello from toolapi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	source := `package main

import (
	"` + programapi.MainImportPath() + `"
)

func main() {
	api := toolapi.New()
	content, err := api.ReadFile("sample.txt", 0, 0)
	if err != nil {
		panic(err)
	}
	if err := toolapi.Emit(map[string]any{
		"summary": "read file through toolapi",
		"result": map[string]any{"content": content},
	}); err != nil {
		panic(err)
	}
}`

	if err := validateGeneratedProgram(source); err != nil {
		t.Fatalf("validateGeneratedProgram: %v", err)
	}
	dir, err := app.writeToolAPIProgramModule(source)
	if err != nil {
		t.Fatalf("writeToolAPIProgramModule: %v", err)
	}
	result, err := app.executeToolAPIProgram(context.Background(), dir, false)
	if err != nil {
		t.Fatalf("executeToolAPIProgram: %v", err)
	}
	if result.Summary != "read file through toolapi" {
		t.Fatalf("unexpected summary: %#v", result)
	}
	got, ok := result.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected result payload: %#v", result.Result)
	}
	if got["content"] != "hello from toolapi\n" {
		t.Fatalf("unexpected content: %#v", got)
	}
}
