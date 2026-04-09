package main

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/dkropachev/juju/pkg/domain"
	artifacttool "github.com/dkropachev/juju/pkg/tools/artifact"
	"github.com/dkropachev/juju/pkg/tools/delegate"
	findunclosed "github.com/dkropachev/juju/pkg/tools/find_unclosed_instances"
	"github.com/dkropachev/juju/pkg/tools/ide"
	tracelifecycle "github.com/dkropachev/juju/pkg/tools/trace_symbol_lifecycle"
	verifytool "github.com/dkropachev/juju/pkg/tools/verify"
)

type ToolComplexity struct {
	Name            string
	RequiredParams  int
	OptionalParams  int
	TotalParams     int
	MaxNestingDepth int
	ComplexityScore int
}

func analyzeSchema(schema *json.RawMessage) (required, optional, maxDepth int) {
	if schema == nil {
		return 0, 0, 0
	}

	var schemaMap map[string]interface{}
	if err := json.Unmarshal(*schema, &schemaMap); err != nil {
		return 0, 0, 0
	}

	// Count required parameters
	if req, ok := schemaMap["required"].([]interface{}); ok {
		required = len(req)
	}

	// Count total parameters
	total := 0
	if props, ok := schemaMap["properties"].(map[string]interface{}); ok {
		total = len(props)

		// Calculate max nesting depth
		for _, prop := range props {
			if propMap, ok := prop.(map[string]interface{}); ok {
				depth := calculateDepth(propMap, 1)
				if depth > maxDepth {
					maxDepth = depth
				}
			}
		}
	}

	optional = total - required
	return required, optional, maxDepth
}

func calculateDepth(obj map[string]interface{}, currentDepth int) int {
	maxDepth := currentDepth

	if objType, ok := obj["type"].(string); ok {
		if objType == "object" {
			if props, ok := obj["properties"].(map[string]interface{}); ok {
				for _, prop := range props {
					if propMap, ok := prop.(map[string]interface{}); ok {
						depth := calculateDepth(propMap, currentDepth+1)
						if depth > maxDepth {
							maxDepth = depth
						}
					}
				}
			}
		} else if objType == "array" {
			if items, ok := obj["items"].(map[string]interface{}); ok {
				depth := calculateDepth(items, currentDepth+1)
				if depth > maxDepth {
					maxDepth = depth
				}
			}
		}
	}

	return maxDepth
}

func main() {
	ideTool := ide.NewIDETool(".")
	defer ideTool.Close()

	catalog := []domain.ToolDefinition{
		delegate.NewInvestigateTool(nil).Definition(),
		delegate.NewImplementTool(nil).Definition(),
		artifacttool.New(nil).Definition(),
		findunclosed.New(nil).Definition(),
		tracelifecycle.New(nil).Definition(),
		verifytool.New(nil).Definition(),
		ideTool.Definition(),
	}

	var complexities []ToolComplexity

	for _, def := range catalog {
		required, optional, depth := analyzeSchema(def.InputSchema)

		complexity := ToolComplexity{
			Name:            string(def.Name),
			RequiredParams:  required,
			OptionalParams:  optional,
			TotalParams:     required + optional,
			MaxNestingDepth: depth,
			ComplexityScore: (required * 3) + (optional * 1) + (depth * 5),
		}

		complexities = append(complexities, complexity)
	}

	// Sort by complexity score
	sort.Slice(complexities, func(i, j int) bool {
		return complexities[i].ComplexityScore > complexities[j].ComplexityScore
	})

	// Print results
	fmt.Println("Tool Complexity Analysis")
	fmt.Println("================================================================================")
	fmt.Printf("\nTotal Tools Analyzed: %d\n\n", len(complexities))

	fmt.Printf("%-20s %8s %8s %8s %8s %8s\n",
		"Tool", "Required", "Optional", "Total", "Depth", "Score")
	fmt.Println("--------------------------------------------------------------------------------")

	for _, tc := range complexities {
		fmt.Printf("%-20s %8d %8d %8d %8d %8d\n",
			tc.Name, tc.RequiredParams, tc.OptionalParams,
			tc.TotalParams, tc.MaxNestingDepth, tc.ComplexityScore)
	}

	// Statistics
	totalRequired := 0
	totalOptional := 0
	maxComplexity := 0
	minComplexity := 999999

	for _, tc := range complexities {
		totalRequired += tc.RequiredParams
		totalOptional += tc.OptionalParams
		if tc.ComplexityScore > maxComplexity {
			maxComplexity = tc.ComplexityScore
		}
		if tc.ComplexityScore < minComplexity {
			minComplexity = tc.ComplexityScore
		}
	}

	fmt.Println("\n================================================================================")
	fmt.Println("Summary Statistics:")
	fmt.Println("--------------------------------------------------------------------------------")
	fmt.Printf("Average Required Parameters: %.2f\n",
		float64(totalRequired)/float64(len(complexities)))
	fmt.Printf("Average Optional Parameters: %.2f\n",
		float64(totalOptional)/float64(len(complexities)))
	fmt.Printf("Most Complex Tool Score:     %d\n", maxComplexity)
	fmt.Printf("Simplest Tool Score:         %d\n", minComplexity)
	fmt.Println("================================================================================")
}
