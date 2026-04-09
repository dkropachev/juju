package shell

type ShellInput struct {
	Command     string   `json:"command"`
	Cwd         *string  `json:"cwd,omitempty"`
	Description *string  `json:"description,omitempty"`
	Env         []string `json:"env,omitempty"`
	KeepAnsi    *bool    `json:"keep_ansi,omitempty"`
}
