package ide

import (
	"testing"
)

func TestProjectInitializerNew(t *testing.T) {
	dir := t.TempDir()
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: dir,
		ConfigDir:  t.TempDir(),
	})

	if pi == nil {
		t.Fatal("expected non-nil initializer")
	}

	// Not initialized yet
	if pi.Profile() != nil {
		t.Error("expected nil profile before Initialize")
	}
}

func TestProjectInitializerInitialize(t *testing.T) {
	// Use the juju project itself
	root := projectRoot(t)

	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})

	if err := pi.Initialize(); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	profile := pi.Profile()
	if profile == nil {
		t.Fatal("expected non-nil profile after Initialize")
	}
	if profile.PrimaryLanguage() != "go" {
		t.Errorf("expected primary 'go', got %q", profile.PrimaryLanguage())
	}
}

func TestProjectInitializerDoubleInit(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})

	// Double initialization should be idempotent
	if err := pi.Initialize(); err != nil {
		t.Fatalf("first Initialize: %v", err)
	}
	if err := pi.Initialize(); err != nil {
		t.Fatalf("second Initialize: %v", err)
	}
}

func TestStrategyForGoProject(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})
	pi.Initialize()

	strategy := pi.StrategyForLanguage("go")
	if strategy.Method != "go_native" {
		t.Errorf("expected 'go_native' for Go, got %q", strategy.Method)
	}
}

func TestStrategyForMinorLanguage(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})
	pi.Initialize()

	// "fortran" doesn't exist in the project at all — should be AI fallback
	strategy := pi.StrategyForLanguage("fortran")
	if strategy.Method != "ai_fallback" {
		t.Errorf("expected 'ai_fallback' for fortran, got %q", strategy.Method)
	}
}

func TestStrategyForRust(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})
	pi.Initialize()

	strategy := pi.StrategyForLanguage("rust")
	// Rust is not a major language in juju project, should be AI fallback
	if strategy.Method != "ai_fallback" {
		t.Errorf("expected 'ai_fallback' for rust in go-only project, got %q", strategy.Method)
	}
}

func TestGetInvestigatorForGo(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})

	inv, cleanup, err := pi.GetInvestigator("go", "")
	if err != nil {
		t.Fatalf("GetInvestigator: %v", err)
	}
	defer cleanup()

	if inv == nil {
		t.Fatal("expected non-nil investigator")
	}

	// Should be a GoInvestigator
	if _, ok := inv.(*GoInvestigator); !ok {
		t.Errorf("expected *GoInvestigator, got %T", inv)
	}
}

func TestGetInvestigatorForUnknown(t *testing.T) {
	root := projectRoot(t)
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: root,
		ConfigDir:  t.TempDir(),
	})

	inv, cleanup, err := pi.GetInvestigator("brainfuck", "")
	if err != nil {
		t.Fatalf("GetInvestigator: %v", err)
	}
	defer cleanup()

	if inv == nil {
		t.Fatal("expected non-nil investigator (should fallback)")
	}

	// Should be AI fallback
	if _, ok := inv.(*AIFallbackInvestigator); !ok {
		t.Errorf("expected *AIFallbackInvestigator, got %T", inv)
	}
}

func TestProjectInitializerClose(t *testing.T) {
	pi := NewProjectInitializer(InitializerConfig{
		ProjectDir: t.TempDir(),
		ConfigDir:  t.TempDir(),
	})

	// Close should not panic even if not initialized
	pi.Close()
}

func TestIDEToolWithLanguageParam(t *testing.T) {
	root := projectRoot(t)
	tool := NewIDETool(root)
	defer tool.Close()

	// The tool should have an initializer
	if tool.initializer == nil {
		t.Fatal("expected non-nil initializer")
	}
}
