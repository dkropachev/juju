package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dkropachev/juju/pkg/domain"
)

const analysisPromptGuide = `Analysis prompt guide:
- Analyze only the current state of the provided file.
- Never refer to changes, diffs, patches, commits, intended edits, or user tasks.
- Never evaluate repository rules directly.
- Return reusable analysis facts that can later be consumed by code-based rule evaluators.
- Keep scope strictly to the provided file content and path.
- Distinguish observations from concerns.
- Do not speculate about unseen files or repository-wide behavior.
- Prefer compact structured output over prose.`

type fileAnalysisSpec struct {
	ID          string
	Title       string
	Description string
	Schema      string
}

type FileAnalysisRequest struct {
	Path         string
	RelativePath string
	Context      string
	Analyses     []string
	ModelID      string
}

type FileAnalysisBatchRequest struct {
	Files   []FileAnalysisRequest
	ModelID string
}

type AIFileAnalysisResult struct {
	Summary      string            `json:"summary"`
	Architecture ArchitectureFacts `json:"architecture"`
	Security     SecurityFacts     `json:"security"`
	Backend      BackendFacts      `json:"backend"`
	Quality      QualityFacts      `json:"quality"`
	Usage        *domain.Usage     `json:"-"`
}

type AIFileAnalysisBatchResult struct {
	Files   []AIAnalyzedFile `json:"files"`
	Usage   *domain.Usage    `json:"-"`
	Retries int              `json:"-"`
}

type AIAnalyzedFile struct {
	RelativePath string            `json:"path"`
	Summary      string            `json:"summary"`
	Architecture ArchitectureFacts `json:"architecture"`
	Security     SecurityFacts     `json:"security"`
	Backend      BackendFacts      `json:"backend"`
	Quality      QualityFacts      `json:"quality"`
}

func fileAnalysisSpecs() []fileAnalysisSpec {
	return []fileAnalysisSpec{
		fileResponsibilityAnalysisSpec,
		fileSecurityPostureAnalysisSpec,
		fileBackendBehaviorAnalysisSpec,
		fileQualityProfileAnalysisSpec,
	}
}

func fileAnalysisSpecByID(id string) (fileAnalysisSpec, bool) {
	for _, spec := range fileAnalysisSpecs() {
		if spec.ID == id {
			return spec, true
		}
	}
	return fileAnalysisSpec{}, false
}

func buildFileAnalysisPrompt(req FileAnalysisRequest) string {
	return buildFileAnalysisBatchPrompt(FileAnalysisBatchRequest{
		Files:   []FileAnalysisRequest{req},
		ModelID: req.ModelID,
	})
}

func buildFileAnalysisBatchPrompt(req FileAnalysisBatchRequest) string {
	specs := requestedAnalysisSpecs(req)
	var out strings.Builder
	out.WriteString(analysisPromptGuide)
	out.WriteString("\n\nTask:\n")
	out.WriteString("- Analyze the current state of each provided file independently.\n")
	out.WriteString("- Produce reusable facts only for the requested analysis types for each file.\n")
	out.WriteString("- Do not mention repository rules or whether the file passes or fails anything.\n")
	out.WriteString("- Omit analysis sections entirely when they are not requested or have no meaningful facts.\n")
	out.WriteString("- Return JSON only matching the composed shape below.\n")
	out.WriteString("- Never compare files to one another. Each file result must depend only on that file's current state.\n\n")

	out.WriteString("Analysis types:\n")
	for _, spec := range specs {
		out.WriteString(fmt.Sprintf("- %s (%s): %s\n", spec.ID, spec.Title, spec.Description))
	}
	out.WriteString("\nOutput schema:\n")
	out.WriteString(buildFileAnalysisBatchSchema(specs))
	out.WriteString("\n\n")
	for i, file := range req.Files {
		out.WriteString(fmt.Sprintf("File %d path: %s\n", i+1, file.RelativePath))
		out.WriteString(fmt.Sprintf("Language hint: %s\n", filepath.Ext(file.RelativePath)))
		if len(file.Analyses) > 0 {
			out.WriteString(fmt.Sprintf("Requested analyses: %s\n", strings.Join(file.Analyses, ", ")))
		}
		out.WriteString("Packed current-state context:\n```text\n")
		out.WriteString(file.Context)
		out.WriteString("\n```\n\n")
	}
	return out.String()
}

func requestedAnalysisSpecs(req FileAnalysisBatchRequest) []fileAnalysisSpec {
	seen := map[string]fileAnalysisSpec{}
	for _, file := range req.Files {
		for _, id := range file.Analyses {
			if spec, ok := fileAnalysisSpecByID(id); ok {
				seen[id] = spec
			}
		}
	}
	if len(seen) == 0 {
		return fileAnalysisSpecs()
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]fileAnalysisSpec, 0, len(keys))
	for _, key := range keys {
		out = append(out, seen[key])
	}
	return out
}

func buildFileAnalysisSchema(specs []fileAnalysisSpec) string {
	if len(specs) == 0 {
		specs = fileAnalysisSpecs()
	}
	var out strings.Builder
	out.WriteString("{\n")
	out.WriteString(`  "summary": "brief current-state summary"`)
	for _, spec := range specs {
		out.WriteString(",\n")
		out.WriteString(fmt.Sprintf("  %q: ", spec.ID))
		lines := strings.Split(spec.Schema, "\n")
		if len(lines) == 1 {
			out.WriteString(lines[0])
			continue
		}
		out.WriteString(lines[0])
		out.WriteByte('\n')
		for i, line := range lines[1:] {
			if i == len(lines)-2 {
				out.WriteString("  ")
				out.WriteString(line)
				continue
			}
			out.WriteString("  ")
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	out.WriteString("\n}")
	return out.String()
}

func buildFileAnalysisBatchSchema(specs []fileAnalysisSpec) string {
	if len(specs) == 0 {
		specs = fileAnalysisSpecs()
	}
	var out strings.Builder
	out.WriteString("{\n")
	out.WriteString(`  "files": [` + "\n")
	out.WriteString("    ")
	schema := buildFileAnalysisSchema(specs)
	lines := strings.Split(schema, "\n")
	for i, line := range lines {
		if i > 0 {
			out.WriteString("    ")
		}
		out.WriteString(line)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	out.WriteString("\n  ]\n")
	out.WriteString("}")
	return out.String()
}

func marshalAnalysisPayload(result *AIFileAnalysisResult) json.RawMessage {
	if result == nil {
		return nil
	}
	data, _ := json.Marshal(result)
	return data
}
