package trace_symbol_lifecycle

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "trace_symbol_lifecycle",
	Package:           "pkg/tools/trace_symbol_lifecycle",
	SpecPath:          "pkg/tools/trace_symbol_lifecycle/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/trace_symbol_lifecycle"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/trace_symbol_lifecycle/*.go", "pkg/tools/trace_symbol_lifecycle/*.md"},
	DependencyGlobs:   []string{"pkg/runtime/composite/*.go", "pkg/cli/delegated_tools.go"},
	ImplementationFiles: []string{
		"pkg/tools/trace_symbol_lifecycle/implementation.go",
	},
	RepairHints: []string{
		"Require symbol and preserve structured composite result formatting.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
