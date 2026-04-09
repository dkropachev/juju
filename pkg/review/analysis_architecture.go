package review

const fileResponsibilityAnalysisSchema = `{
  "primary_responsibility": "",
  "responsibilities": [],
  "architectural_role": "",
  "boundary_concerns": [],
  "unnecessary_abstractions": [],
  "confidence": ""
}`

var fileResponsibilityAnalysisSpec = fileAnalysisSpec{
	ID:          "architecture",
	Title:       "File Responsibility Profile",
	Description: "Identify the file's current responsibilities, architectural role, boundary concerns, and unnecessary abstractions in its current state.",
	Schema:      fileResponsibilityAnalysisSchema,
}

type ArchitectureFacts struct {
	PrimaryResponsibility   string   `json:"primary_responsibility"`
	Responsibilities        []string `json:"responsibilities,omitempty"`
	ArchitecturalRole       string   `json:"architectural_role,omitempty"`
	BoundaryConcerns        []string `json:"boundary_concerns,omitempty"`
	UnnecessaryAbstractions []string `json:"unnecessary_abstractions,omitempty"`
	Confidence              string   `json:"confidence,omitempty"`
}
