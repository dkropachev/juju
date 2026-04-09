package search

type FsSearchInput struct {
	Pattern         string  `json:"pattern"`
	Path            *string `json:"path,omitempty"`
	Glob            *string `json:"glob,omitempty"`
	Type            *string `json:"type,omitempty"`
	OutputMode      *string `json:"output_mode,omitempty"`
	HeadLimit       *int    `json:"head_limit,omitempty"`
	Offset          *int    `json:"offset,omitempty"`
	ContextA        *int    `json:"-A,omitempty"`
	ContextB        *int    `json:"-B,omitempty"`
	ContextC        *int    `json:"-C,omitempty"`
	LineNumbers     *bool   `json:"-n,omitempty"`
	CaseInsensitive *bool   `json:"-i,omitempty"`
	Multiline       *bool   `json:"multiline,omitempty"`
}
