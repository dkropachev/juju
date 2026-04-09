package review

const fileQualityProfileAnalysisSchema = `{
  "readability_concerns": [],
  "complexity_concerns": [],
  "confidence": ""
}`

var fileQualityProfileAnalysisSpec = fileAnalysisSpec{
	ID:          "quality",
	Title:       "File Quality Profile",
	Description: "Identify readability and complexity concerns visible in the current state of the file.",
	Schema:      fileQualityProfileAnalysisSchema,
}

type QualityFacts struct {
	ReadabilityConcerns []string `json:"readability_concerns,omitempty"`
	ComplexityConcerns  []string `json:"complexity_concerns,omitempty"`
	Confidence          string   `json:"confidence,omitempty"`
}
