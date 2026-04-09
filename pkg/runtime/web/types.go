package web

type Request struct {
	Operation string
	URL       string
	Query     string
	Limit     int
	Goal      string
	Context   string
}

type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

type Result struct {
	Operation string          `json:"operation"`
	URL       string          `json:"url,omitempty"`
	Title     string          `json:"title,omitempty"`
	Content   string          `json:"content,omitempty"`
	Results   []SearchResult  `json:"results,omitempty"`
	Research  *ResearchResult `json:"research,omitempty"`
}

type ResearchResult struct {
	Summary    string         `json:"summary"`
	Sources    []SearchResult `json:"sources,omitempty"`
	Searches   []string       `json:"searches,omitempty"`
	Iterations int            `json:"iterations"`
}
