package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
)

// ManagedTool extends Tool with lifecycle metadata used by maintenance commands.
type ManagedTool interface {
	Tool
	ManagedMetadata() ManagedToolMetadata
}

// ManagedToolMetadata describes the engineering contract for a managed tool.
type ManagedToolMetadata struct {
	Name                    domain.ToolName `json:"name"`
	Family                  string          `json:"family,omitempty"`
	Package                 string          `json:"package"`
	SpecPath                string          `json:"spec_path"`
	SupportsDiagnosis       bool            `json:"supports_diagnosis"`
	UnitTestPackages        []string        `json:"unit_test_packages,omitempty"`
	IntegrationTestPackages []string        `json:"integration_test_packages,omitempty"`
	RequiredFiles           []string        `json:"required_files,omitempty"`
	AllowedExtraGlobs       []string        `json:"allowed_extra_globs,omitempty"`
	OwnedGlobs              []string        `json:"owned_globs,omitempty"`
	DependencyGlobs         []string        `json:"dependency_globs,omitempty"`
	ForbiddenWriteGlobs     []string        `json:"forbidden_write_globs,omitempty"`
	ImplementationFiles     []string        `json:"implementation_files,omitempty"`
	RepairHints             []string        `json:"repair_hints,omitempty"`
}

// Validate checks that lifecycle metadata is usable.
func (m ManagedToolMetadata) Validate() error {
	if strings.TrimSpace(string(m.Name)) == "" {
		return fmt.Errorf("managed tool name is required")
	}
	if strings.TrimSpace(m.Package) == "" {
		return fmt.Errorf("managed tool package is required")
	}
	if strings.TrimSpace(m.SpecPath) == "" {
		return fmt.Errorf("managed tool spec path is required")
	}
	if m.SupportsDiagnosis && len(m.UnitTestPackages) == 0 {
		return fmt.Errorf("managed tool %q must declare unit test packages", m.Name)
	}
	if len(m.RequiredFiles) == 0 {
		return fmt.Errorf("managed tool %q must declare required files", m.Name)
	}
	if len(m.OwnedGlobs) == 0 {
		return fmt.Errorf("managed tool %q must declare owned globs", m.Name)
	}
	return nil
}

// ResolvedSpecPath converts the repo-relative spec path into an absolute path.
func (m ManagedToolMetadata) ResolvedSpecPath(repoRoot string) string {
	if filepath.IsAbs(m.SpecPath) {
		return m.SpecPath
	}
	return filepath.Join(repoRoot, filepath.FromSlash(m.SpecPath))
}

// TestCommands returns the standard unit and optional integration go test commands.
func (m ManagedToolMetadata) TestCommands(repoRoot string, includeIntegration bool) []ManagedTestCommand {
	out := make([]ManagedTestCommand, 0, len(m.UnitTestPackages)+len(m.IntegrationTestPackages))
	for _, pkg := range uniqueStrings(m.UnitTestPackages) {
		out = append(out, ManagedTestCommand{
			Kind:    "unit",
			Dir:     repoRoot,
			Command: []string{"go", "test", pkg},
		})
	}
	if includeIntegration {
		for _, pkg := range uniqueStrings(m.IntegrationTestPackages) {
			out = append(out, ManagedTestCommand{
				Kind:    "integration",
				Dir:     repoRoot,
				Command: []string{"go", "test", pkg},
			})
		}
	}
	return out
}

// HasSpec reports whether the declared spec file exists under repoRoot.
func (m ManagedToolMetadata) HasSpec(repoRoot string) bool {
	_, err := os.Stat(m.ResolvedSpecPath(repoRoot))
	return err == nil
}

// ManagedTestCommand is a concrete test command produced from metadata.
type ManagedTestCommand struct {
	Kind    string   `json:"kind"`
	Dir     string   `json:"dir"`
	Command []string `json:"command"`
}

func uniqueStrings(values []string) []string {
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || slices.Contains(out, value) {
			continue
		}
		out = append(out, value)
	}
	return out
}

// RepairGlobs returns the allowed globs for self-healing edits.
func (m ManagedToolMetadata) RepairGlobs() []string {
	combined := append(append([]string{}, m.OwnedGlobs...), m.DependencyGlobs...)
	return uniqueStrings(combined)
}
