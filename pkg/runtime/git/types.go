package git

type GitInput struct {
	Prompt string  `json:"prompt"`
	Cwd    *string `json:"cwd,omitempty"`
}

type StructuredRequest struct {
	Operation string
	BaseRef   string
	Ref       string
	Path      string
	Limit     int
}

type StructuredResult struct {
	Operation string      `json:"operation"`
	BaseRef   string      `json:"base_ref,omitempty"`
	Ref       string      `json:"ref,omitempty"`
	Path      string      `json:"path,omitempty"`
	Data      interface{} `json:"data,omitempty"`
}
