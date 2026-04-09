package delegate

import basetools "github.com/dkropachev/juju/pkg/tools"

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return basetools.ManagedToolMetadata{
		Name:              t.name,
		Family:            "delegate",
		Package:           "pkg/tools/delegate",
		SpecPath:          "pkg/tools/delegate/spec.md",
		SupportsDiagnosis: true,
		UnitTestPackages:  []string{"./pkg/tools/delegate"},
		RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
		OwnedGlobs:        []string{"pkg/tools/delegate/*.go", "pkg/tools/delegate/*.md"},
		DependencyGlobs:   []string{"pkg/cli/delegated_tools.go", "pkg/orchestrator/orchestrator.go"},
		ImplementationFiles: []string{
			"pkg/tools/delegate/implementation.go",
		},
		RepairHints: []string{
			"Investigate and implement share the same package and contract; keep both behaviors working.",
			"Preserve composite result formatting and delegated session accounting.",
		},
	}
}
