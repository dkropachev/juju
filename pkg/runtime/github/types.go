package github

type Request struct {
	Operation string
	Repo      string
	Number    int
	Path      string
	Ref       string
	Query     string
	Limit     int
}

type Result struct {
	Operation string      `json:"operation"`
	Repo      string      `json:"repo,omitempty"`
	Number    int         `json:"number,omitempty"`
	Path      string      `json:"path,omitempty"`
	Ref       string      `json:"ref,omitempty"`
	Query     string      `json:"query,omitempty"`
	Data      interface{} `json:"data,omitempty"`
	URL       string      `json:"url,omitempty"`
}
