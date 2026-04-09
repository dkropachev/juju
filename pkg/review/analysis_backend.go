package review

const fileBackendBehaviorAnalysisSchema = `{
  "side_effects": [],
  "error_handling_weaknesses": [],
  "backend_risks": [],
  "confidence": ""
}`

var fileBackendBehaviorAnalysisSpec = fileAnalysisSpec{
	ID:          "backend",
	Title:       "File Backend Behavior",
	Description: "Identify the file's current side effects, backend risks, and error-handling weaknesses visible in its current state.",
	Schema:      fileBackendBehaviorAnalysisSchema,
}

type BackendFacts struct {
	SideEffects             []string `json:"side_effects,omitempty"`
	ErrorHandlingWeaknesses []string `json:"error_handling_weaknesses,omitempty"`
	BackendRisks            []string `json:"backend_risks,omitempty"`
	Confidence              string   `json:"confidence,omitempty"`
}
