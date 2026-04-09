package ide

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverProjectGoOnly(t *testing.T) {
	// Use the juju project itself
	root := projectRoot(t)

	profile, err := DiscoverProject(root)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	if profile.TotalFiles == 0 {
		t.Fatal("expected non-zero total files")
	}

	// Go should be the primary language
	primary := profile.PrimaryLanguage()
	if primary != "go" {
		t.Errorf("expected primary language 'go', got %q", primary)
	}

	// Go should be major
	if !profile.IsMajorLanguage("go") {
		t.Error("expected Go to be a major language")
	}

	// Should have found .go files
	var goProfile *LanguageProfile
	for i := range profile.Languages {
		if profile.Languages[i].Language == "go" {
			goProfile = &profile.Languages[i]
			break
		}
	}
	if goProfile == nil {
		t.Fatal("Go language not found in profile")
	}
	if goProfile.FileCount < 10 {
		t.Errorf("expected at least 10 Go files, got %d", goProfile.FileCount)
	}
	if !goProfile.HasMarker {
		t.Error("expected Go to have go.mod marker")
	}
}

func TestDiscoverProjectMixed(t *testing.T) {
	// Create a temp project with mixed languages
	dir := t.TempDir()

	// Create Go files (60%)
	for i := 0; i < 6; i++ {
		os.WriteFile(filepath.Join(dir, "main"+string(rune('0'+i))+".go"), []byte("package main"), 0644)
	}
	// Create Rust files (30%)
	for i := 0; i < 3; i++ {
		os.WriteFile(filepath.Join(dir, "lib"+string(rune('0'+i))+".rs"), []byte("fn main() {}"), 0644)
	}
	// Create Python file (10%)
	os.WriteFile(filepath.Join(dir, "script.py"), []byte("print('hello')"), 0644)

	// Add markers
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module test"), 0644)
	os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]"), 0644)

	profile, err := DiscoverProject(dir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	if profile.TotalFiles != 10 {
		t.Errorf("expected 10 files, got %d", profile.TotalFiles)
	}

	// Go and Rust should be major
	if !profile.IsMajorLanguage("go") {
		t.Error("expected Go to be major")
	}
	if !profile.IsMajorLanguage("rust") {
		t.Error("expected Rust to be major")
	}
	// Python at 10% is above 5% threshold
	if !profile.IsMajorLanguage("python") {
		t.Error("expected Python to be major (10% > 5% threshold)")
	}
}

func TestDiscoverProjectMinorLanguage(t *testing.T) {
	dir := t.TempDir()

	// 97 Go files, 3 Python files = 3% Python = minor
	for i := 0; i < 97; i++ {
		os.WriteFile(filepath.Join(dir, "f"+itoa(i)+".go"), []byte("package main"), 0644)
	}
	for i := 0; i < 3; i++ {
		os.WriteFile(filepath.Join(dir, "s"+itoa(i)+".py"), []byte("pass"), 0644)
	}

	profile, err := DiscoverProject(dir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	if profile.IsMajorLanguage("python") {
		t.Error("expected Python to be minor (3% < 5% threshold)")
	}
	if !profile.IsMajorLanguage("go") {
		t.Error("expected Go to be major")
	}

	if len(profile.MinorLangs) == 0 {
		t.Error("expected at least one minor language")
	}
}

func TestDiscoverProjectMarkerPromotesMajor(t *testing.T) {
	dir := t.TempDir()

	// 95 Go files, 2 Rust files (2%), but with Cargo.toml marker
	for i := 0; i < 95; i++ {
		os.WriteFile(filepath.Join(dir, "f"+itoa(i)+".go"), []byte("package main"), 0644)
	}
	for i := 0; i < 2; i++ {
		os.WriteFile(filepath.Join(dir, "lib"+itoa(i)+".rs"), []byte("fn main() {}"), 0644)
	}
	os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]"), 0644)

	// Marker should be in config dir only
	for i := 0; i < 3; i++ {
		os.WriteFile(filepath.Join(dir, "s"+itoa(i)+".py"), []byte("pass"), 0644)
	}

	profile, err := DiscoverProject(dir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	// Rust has Cargo.toml marker, so it's promoted to major even at 2%
	if !profile.IsMajorLanguage("rust") {
		t.Error("expected Rust to be major (has Cargo.toml marker)")
	}
}

func TestDiscoverProjectEmpty(t *testing.T) {
	dir := t.TempDir()

	profile, err := DiscoverProject(dir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	if profile.TotalFiles != 0 {
		t.Errorf("expected 0 files, got %d", profile.TotalFiles)
	}
	if profile.PrimaryLanguage() != "unknown" {
		t.Errorf("expected 'unknown' primary, got %q", profile.PrimaryLanguage())
	}
}

func TestDiscoverProjectSkipsDirs(t *testing.T) {
	dir := t.TempDir()

	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0644)

	// node_modules should be skipped
	nodeDir := filepath.Join(dir, "node_modules", "dep")
	os.MkdirAll(nodeDir, 0755)
	for i := 0; i < 100; i++ {
		os.WriteFile(filepath.Join(nodeDir, "f"+itoa(i)+".js"), []byte("var x;"), 0644)
	}

	// .git should be skipped
	gitDir := filepath.Join(dir, ".git", "objects")
	os.MkdirAll(gitDir, 0755)
	os.WriteFile(filepath.Join(gitDir, "info.go"), []byte("package git"), 0644)

	profile, err := DiscoverProject(dir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	// Only the one main.go should be counted
	if profile.TotalFiles != 1 {
		t.Errorf("expected 1 file (main.go only), got %d", profile.TotalFiles)
	}
}

func TestPrimaryLanguage(t *testing.T) {
	profile := &ProjectProfile{
		Languages: []LanguageProfile{
			{Language: "rust", FileCount: 100},
			{Language: "go", FileCount: 50},
			{Language: "python", FileCount: 10},
		},
	}

	if primary := profile.PrimaryLanguage(); primary != "rust" {
		t.Errorf("expected 'rust' primary, got %q", primary)
	}
}

// --- Helpers ---

func itoa(i int) string {
	s := ""
	if i == 0 {
		return "0"
	}
	for i > 0 {
		s = string(rune('0'+i%10)) + s
		i /= 10
	}
	return s
}
