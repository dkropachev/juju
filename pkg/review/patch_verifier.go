package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (r *Runtime) VerifyPatch(ctx context.Context, diff string) (*PatchVerificationResult, error) {
	changed := parseUnifiedDiffPaths(diff)
	if len(changed) == 0 {
		return &PatchVerificationResult{}, nil
	}
	var verified, missing []string
	for _, rel := range changed {
		if rel == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(r.cwd, filepath.FromSlash(rel))); err == nil {
			verified = append(verified, rel)
		} else {
			missing = append(missing, rel)
		}
	}
	var result *RunResult
	var err error
	if len(verified) > 0 {
		result, err = r.ValidatePaths(ctx, verified)
		if err != nil {
			return nil, err
		}
	}
	advisories := patchAdvisories(diff)
	if result != nil {
		for _, rt := range result.ReviewTypes {
			for _, rule := range rt.RuleResults {
				if rule.Status == StatusWarning || rule.Status == StatusFail {
					advisories = append(advisories, fmt.Sprintf("%s/%s: %s", rt.ID, rule.RuleID, rule.Summary))
				}
			}
		}
	}
	return &PatchVerificationResult{
		ChangedFiles:  changed,
		VerifiedFiles: uniqueStrings(verified),
		MissingFiles:  uniqueStrings(missing),
		Advisories:    uniqueStrings(advisories),
		Result:        result,
	}, nil
}

func (r *Runtime) VerifyPatchFile(ctx context.Context, diffPath string) (*PatchVerificationResult, error) {
	data, err := os.ReadFile(diffPath)
	if err != nil {
		return nil, fmt.Errorf("read diff file %s: %w", diffPath, err)
	}
	return r.VerifyPatch(ctx, string(data))
}

func parseUnifiedDiffPaths(diff string) []string {
	lines := strings.Split(diff, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "+++ ") {
			path := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if path == "/dev/null" {
				continue
			}
			out = append(out, normalizeDiffPath(path))
			continue
		}
		if strings.HasPrefix(line, "diff --git ") {
			parts := strings.Fields(line)
			if len(parts) >= 4 {
				out = append(out, normalizeDiffPath(parts[3]))
			}
		}
	}
	return uniqueStrings(out)
}

func normalizeDiffPath(path string) string {
	path = strings.TrimSpace(path)
	path = strings.TrimPrefix(path, "a/")
	path = strings.TrimPrefix(path, "b/")
	return filepath.ToSlash(path)
}

func patchAdvisories(diff string) []string {
	var out []string
	upper := strings.ToUpper(diff)
	if strings.Contains(upper, "DELETE FROM") || strings.Contains(upper, "UPDATE ") {
		out = append(out, "patch touches SQL/CQL mutation statements; verify WHERE clauses and data safety")
	}
	if strings.Contains(upper, "CREATE TABLE") || strings.Contains(upper, "ALTER TABLE") || strings.Contains(upper, "DROP TABLE") {
		out = append(out, "patch changes schema statements; verify migration compatibility and idempotence")
	}
	if strings.Contains(diff, ".Lock(") && (strings.Contains(diff, "ReadFile(") || strings.Contains(diff, "http.Get(")) {
		out = append(out, "patch may hold locks across IO; review contention risk")
	}
	return uniqueStrings(out)
}
