package toolproxy

import basetools "github.com/dkropachev/juju/pkg/tools"

var managedMetadata = basetools.ManagedToolMetadata{
	Name:              ToolName,
	Family:            "tool_proxy",
	Package:           "pkg/tools/tool_proxy",
	SpecPath:          "pkg/tools/tool_proxy/spec.md",
	SupportsDiagnosis: true,
	UnitTestPackages:  []string{"./pkg/tools/tool_proxy"},
	RequiredFiles:     []string{"implementation.go", "managed.go", "spec.md"},
	OwnedGlobs:        []string{"pkg/tools/tool_proxy/*.go", "pkg/tools/tool_proxy/*.md"},
	DependencyGlobs:   []string{"pkg/runtime/toolproxy/*.go", "pkg/cli/fallback.go", "pkg/cli/tool_api_program.go"},
	ImplementationFiles: []string{
		"pkg/tools/tool_proxy/implementation.go",
		"pkg/runtime/toolproxy/service.go",
		"pkg/runtime/toolproxy/adapters.go",
	},
	RepairHints: []string{
		"Preserve the JSON envelope returned to the model.",
		"Keep fallback telemetry embedded in diagnostics so runtime analysis remains possible.",
	},
}

func (t *Tool) ManagedMetadata() basetools.ManagedToolMetadata {
	return managedMetadata
}
