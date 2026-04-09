package verify

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "verify",
	Package:           "pkg/tools/verify",
	SpecPath:          "pkg/tools/verify/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/verify"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/verify/*.go", "pkg/tools/verify/*.md"},
	DependencyGlobs:   []string{"pkg/runtime/composite/*.go", "pkg/cli/delegated_tools.go"},
	ImplementationFiles: []string{
		"pkg/tools/verify/implementation.go",
	},
	RepairHints: []string{
		"Preserve verification target handling and structured pass/fail checks.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
