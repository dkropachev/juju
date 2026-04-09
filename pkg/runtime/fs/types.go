package fs

import "github.com/dkropachev/juju/pkg/domain"

type ReadInput struct {
	FilePath        string `json:"file_path"`
	StartLine       *int   `json:"start_line,omitempty"`
	EndLine         *int   `json:"end_line,omitempty"`
	ShowLineNumbers *bool  `json:"show_line_numbers,omitempty"`
}

type WriteInput struct {
	FilePath  string `json:"file_path"`
	Content   string `json:"content"`
	Overwrite *bool  `json:"overwrite,omitempty"`
}

type PatchInput struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll *bool  `json:"replace_all,omitempty"`
}

type RemoveInput struct {
	Path string `json:"path"`
}

type UndoInput struct {
	Path string `json:"path"`
}

type TodoWriteInput struct {
	Todos []domain.Todo `json:"todos"`
}
