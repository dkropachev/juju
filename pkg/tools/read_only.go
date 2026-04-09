package tools

import "github.com/dkropachev/juju/pkg/domain"

var readOnlyToolNames = map[domain.ToolName]struct{}{
	"artifact":                    {},
	"analyze_tool_proxy_failures": {},
	"investigate":                 {},
	"find_unclosed_instances":     {},
	"trace_symbol_lifecycle":      {},
	"tool_proxy":                  {},
	"verify":                      {},
}

// MaxToolUseConcurrency is the maximum number of read-only tools that can
// execute concurrently in a single turn.
const MaxToolUseConcurrency = 10

// IsReadOnlyTool returns whether a tool name corresponds to a read-only tool.
func IsReadOnlyTool(name domain.ToolName) bool {
	_, ok := readOnlyToolNames[name]
	return ok
}
