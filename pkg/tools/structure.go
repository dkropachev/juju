package tools

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// StructureReport summarizes strict package-layout validation for a managed tool.
type StructureReport struct {
	Valid              bool     `json:"valid"`
	PackagePath        string   `json:"package_path"`
	MissingFiles       []string `json:"missing_files,omitempty"`
	UnexpectedFiles    []string `json:"unexpected_files,omitempty"`
	MissingUnitTests   bool     `json:"missing_unit_tests,omitempty"`
	InvalidOwnedGlobs  []string `json:"invalid_owned_globs,omitempty"`
	InvalidRepairGlobs []string `json:"invalid_repair_globs,omitempty"`
	Errors             []string `json:"errors,omitempty"`
}

func (r StructureReport) Summary() string {
	if r.Valid {
		return "ok"
	}
	var parts []string
	if len(r.MissingFiles) > 0 {
		parts = append(parts, fmt.Sprintf("missing=%d", len(r.MissingFiles)))
	}
	if len(r.UnexpectedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("unexpected=%d", len(r.UnexpectedFiles)))
	}
	if r.MissingUnitTests {
		parts = append(parts, "tests=missing")
	}
	if len(r.Errors) > 0 {
		parts = append(parts, fmt.Sprintf("errors=%d", len(r.Errors)))
	}
	if len(parts) == 0 {
		return "invalid"
	}
	return strings.Join(parts, " ")
}

// ValidateManagedToolStructure enforces strict package layout rules for a managed tool.
func ValidateManagedToolStructure(repoRoot string, meta ManagedToolMetadata) StructureReport {
	report := StructureReport{
		Valid:       true,
		PackagePath: meta.Package,
	}
	pkgRoot := filepath.Join(repoRoot, filepath.FromSlash(meta.Package))
	info, err := os.Stat(pkgRoot)
	if err != nil || !info.IsDir() {
		report.Valid = false
		report.Errors = append(report.Errors, fmt.Sprintf("package directory missing: %s", meta.Package))
		return report
	}

	required := uniqueStrings(meta.RequiredFiles)
	for _, rel := range required {
		full := filepath.Join(pkgRoot, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			report.Valid = false
			report.MissingFiles = append(report.MissingFiles, path.Join(meta.Package, filepath.ToSlash(rel)))
			continue
		}
		if !info.IsDir() && info.Size() == 0 {
			report.Valid = false
			report.Errors = append(report.Errors, fmt.Sprintf("required file is empty: %s", path.Join(meta.Package, filepath.ToSlash(rel))))
		}
	}

	// Every owned/dependency glob must resolve to at least one existing path so repairs stay bounded.
	for _, glob := range meta.OwnedGlobs {
		if !globMatchesExisting(repoRoot, glob) {
			report.Valid = false
			report.InvalidOwnedGlobs = append(report.InvalidOwnedGlobs, glob)
		}
	}
	for _, glob := range meta.DependencyGlobs {
		if !globMatchesExisting(repoRoot, glob) {
			report.Valid = false
			report.InvalidRepairGlobs = append(report.InvalidRepairGlobs, glob)
		}
	}

	hasTest := false
	allowed := append([]string{
		path.Join(meta.Package, "*.go"),
		path.Join(meta.Package, "*.md"),
	}, meta.AllowedExtraGlobs...)
	_ = filepath.WalkDir(pkgRoot, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			report.Valid = false
			report.Errors = append(report.Errors, walkErr.Error())
			return nil
		}
		if d.IsDir() {
			return nil
		}
		relRepo, err := filepath.Rel(repoRoot, current)
		if err != nil {
			return nil
		}
		relRepo = filepath.ToSlash(relRepo)
		if strings.HasSuffix(relRepo, "_test.go") {
			hasTest = true
		}
		if pathMatchesAny(relRepo, meta.RequiredFiles, meta.Package) || pathMatchesAny(relRepo, allowed, "") {
			return nil
		}
		report.Valid = false
		report.UnexpectedFiles = append(report.UnexpectedFiles, relRepo)
		return nil
	})
	if !hasTest {
		report.Valid = false
		report.MissingUnitTests = true
	}

	return report
}

// ValidateRepairPaths checks that a self-healing write set stays within the managed tool boundary.
func ValidateRepairPaths(paths []string, meta ManagedToolMetadata) error {
	allowed := meta.RepairGlobs()
	for _, item := range uniqueStrings(paths) {
		item = filepath.ToSlash(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if pathMatchesAny(item, meta.ForbiddenWriteGlobs, "") {
			return fmt.Errorf("path %q is forbidden by repair rules", item)
		}
		if !pathMatchesAny(item, allowed, "") {
			return fmt.Errorf("path %q is outside allowed repair globs", item)
		}
	}
	return nil
}

func globMatchesExisting(repoRoot, pattern string) bool {
	repoRoot = filepath.Clean(repoRoot)
	normalized := filepath.ToSlash(strings.TrimSpace(pattern))
	if normalized == "" {
		return false
	}
	if strings.Contains(normalized, "*") {
		found := false
		_ = filepath.WalkDir(repoRoot, func(current string, d fs.DirEntry, err error) error {
			if err != nil || found {
				return nil
			}
			rel, relErr := filepath.Rel(repoRoot, current)
			if relErr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if pathMatchesPattern(rel, normalized) {
				found = true
			}
			return nil
		})
		return found
	}
	_, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(normalized)))
	return err == nil
}

func pathMatchesAny(candidate string, patterns []string, packagePath string) bool {
	for _, pattern := range patterns {
		pattern = filepath.ToSlash(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if packagePath != "" && !strings.Contains(pattern, "/") {
			pattern = path.Join(packagePath, pattern)
		}
		if pathMatchesPattern(candidate, pattern) {
			return true
		}
	}
	return false
}

func pathMatchesPattern(candidate, pattern string) bool {
	candidate = filepath.ToSlash(candidate)
	pattern = filepath.ToSlash(pattern)
	switch {
	case strings.HasSuffix(pattern, "/**"):
		prefix := strings.TrimSuffix(pattern, "/**")
		return candidate == prefix || strings.HasPrefix(candidate, prefix+"/")
	case strings.HasSuffix(pattern, "/*"):
		prefix := strings.TrimSuffix(pattern, "/*")
		if !strings.HasPrefix(candidate, prefix+"/") {
			return false
		}
		return !strings.Contains(strings.TrimPrefix(candidate, prefix+"/"), "/")
	default:
		if matched, err := path.Match(pattern, candidate); err == nil && matched {
			return true
		}
	}
	return candidate == pattern
}
