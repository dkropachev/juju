package find_unclosed_instances

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "find_unclosed_instances",
	Package:           "pkg/tools/find_unclosed_instances",
	SpecPath:          "pkg/tools/find_unclosed_instances/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/find_unclosed_instances"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/find_unclosed_instances/*.go", "pkg/tools/find_unclosed_instances/*.md"},
	DependencyGlobs:   []string{"pkg/runtime/composite/*.go", "pkg/cli/delegated_tools.go"},
	ImplementationFiles: []string{
		"pkg/tools/find_unclosed_instances/implementation.go",
	},
	RepairHints: []string{
		"Require class_name and preserve structured composite results.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
