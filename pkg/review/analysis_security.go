package review

const fileSecurityPostureAnalysisSchema = `{
  "external_inputs": [],
  "validation_weaknesses": [],
  "security_concerns": [],
  "confidence": ""
}`

var fileSecurityPostureAnalysisSpec = fileAnalysisSpec{
	ID:          "security",
	Title:       "File Security Posture",
	Description: "Identify current external inputs, validation weaknesses, and security concerns visible in this file's current state.",
	Schema:      fileSecurityPostureAnalysisSchema,
}

type SecurityFacts struct {
	ExternalInputs       []string `json:"external_inputs,omitempty"`
	ValidationWeaknesses []string `json:"validation_weaknesses,omitempty"`
	SecurityConcerns     []string `json:"security_concerns,omitempty"`
	Confidence           string   `json:"confidence,omitempty"`
}
