package ide

import "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = tools.ManagedToolMetadata{
	Name:              toolName,
	Family:            "ide",
	Package:           "pkg/tools/ide",
	SpecPath:          "pkg/tools/ide/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/ide"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md", "api.go"},
	OwnedGlobs:        []string{"pkg/tools/ide/*.go", "pkg/tools/ide/*.md", "pkg/tools/ide/benchmark/**"},
	AllowedExtraGlobs: []string{"pkg/tools/ide/benchmark/**"},
	ImplementationFiles: []string{
		"pkg/tools/ide/implementation.go",
		"pkg/tools/ide/project_initializer.go",
		"pkg/tools/ide/go_investigator.go",
		"pkg/tools/ide/lsp_investigator.go",
	},
	RepairHints: []string{
		"Preserve result size budgeting and too-large fallbacks.",
		"Keep mode-specific validation consistent with the schema.",
	},
}

func (t *IDETool) ManagedMetadata() tools.ManagedToolMetadata {
	return managedMetadata
}
