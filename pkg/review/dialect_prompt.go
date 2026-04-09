package review

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
)

type SQLDialectRequest struct {
	RelativePath   string
	Content        string
	Candidates     []string
	RepoHints      []string
	MaxPromptChars int
	ModelID        string
}

type SQLDialectResult struct {
	Dialect          string        `json:"dialect"`
	Confidence       string        `json:"confidence"`
	Reason           string        `json:"reason"`
	Source           string        `json:"source,omitempty"`
	AttemptedDialect string        `json:"attempted_dialect,omitempty"`
	Usage            *domain.Usage `json:"-"`
	Retries          int           `json:"-"`
}

func buildSQLDialectPrompt(req SQLDialectRequest) string {
	hints := selectRepoHintsForPath(req.RelativePath, req.RepoHints, 6)
	content := packSQLDialectContent(req.Content, req.MaxPromptChars)
	var out strings.Builder
	out.WriteString("Classify the SQL-family dialect of the provided file.\n")
	out.WriteString("Return JSON only.\n")
	out.WriteString("Use only the provided file content, path, and repo hints.\n")
	out.WriteString("Prefer 'unknown' if the evidence is weak.\n\n")
	out.WriteString("Output schema:\n")
	out.WriteString("{\"dialect\":\"\", \"confidence\":\"\", \"reason\":\"\"}\n\n")
	if len(req.Candidates) > 0 {
		out.WriteString(fmt.Sprintf("Allowed dialects: %s\n", strings.Join(req.Candidates, ", ")))
	}
	if len(hints) > 0 {
		out.WriteString("Repository hints:\n")
		for _, hint := range hints {
			out.WriteString("- ")
			out.WriteString(hint)
			out.WriteByte('\n')
		}
	}
	out.WriteString(fmt.Sprintf("File path: %s\n", req.RelativePath))
	out.WriteString("File content:\n```sql\n")
	out.WriteString(content)
	out.WriteString("\n```")
	return out.String()
}

func marshalSQLDialectPayload(result *SQLDialectResult) json.RawMessage {
	if result == nil {
		return nil
	}
	data, _ := json.Marshal(result)
	return data
}
