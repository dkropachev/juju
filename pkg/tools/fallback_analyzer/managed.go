package fallbackanalyzer

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "fallback_analyzer",
	Package:           "pkg/tools/fallback_analyzer",
	SpecPath:          "pkg/tools/fallback_analyzer/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/fallback_analyzer"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/fallback_analyzer/*.go", "pkg/tools/fallback_analyzer/*.md"},
	DependencyGlobs:   []string{"pkg/cli/fallback.go", "pkg/cli/fallback_analyzer.go"},
	ImplementationFiles: []string{
		"pkg/tools/fallback_analyzer/implementation.go",
	},
	RepairHints: []string{
		"Preserve filters for scope, area, fallback layer, trigger, and outcome.",
		"Keep tool_proxy-focused analysis wording stable.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
