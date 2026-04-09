package artifact

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "artifact",
	Package:           "pkg/tools/artifact",
	SpecPath:          "pkg/tools/artifact/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/artifact"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/artifact/*.go", "pkg/tools/artifact/*.md"},
	ImplementationFiles: []string{
		"pkg/tools/artifact/implementation.go",
	},
	RepairHints: []string{
		"Preserve compact artifact reads and avoid replaying oversized payloads inline.",
		"Keep schema, execution behavior, and output envelope aligned.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
