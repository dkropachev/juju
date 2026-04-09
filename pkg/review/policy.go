package review

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type ReviewPolicy struct {
	Version       int                  `json:"version,omitempty" yaml:"version"`
	Layers        []PolicyLayer        `json:"layers,omitempty" yaml:"layers"`
	BannedImports []PolicyBannedImport `json:"banned_imports,omitempty" yaml:"banned_imports"`
	Architecture  PolicyArchitecture   `json:"architecture,omitempty" yaml:"architecture"`
	Security      PolicySecurity       `json:"security,omitempty" yaml:"security"`
	QA            PolicyQA             `json:"qa,omitempty" yaml:"qa"`
	Performance   PolicyPerformance    `json:"performance,omitempty" yaml:"performance"`
	Observability PolicyObservability  `json:"observability,omitempty" yaml:"observability"`
	Wrappers      []string             `json:"wrappers,omitempty" yaml:"wrappers"`
	Hash          string               `json:"hash,omitempty" yaml:"-"`
}

type PolicyLayer struct {
	Name      string   `json:"name,omitempty" yaml:"name"`
	MayImport []string `json:"may_import,omitempty" yaml:"may_import"`
}

type PolicyBannedImport struct {
	Package   string   `json:"package,omitempty" yaml:"package"`
	AllowedIn []string `json:"allowed_in,omitempty" yaml:"allowed_in"`
}

type PolicyArchitecture struct {
	ContextWrappers []string `json:"context_wrappers,omitempty" yaml:"context_wrappers"`
	ResourceOpeners []string `json:"resource_openers,omitempty" yaml:"resource_openers"`
	ResourceClosers []string `json:"resource_closers,omitempty" yaml:"resource_closers"`
	UtilityPackages []string `json:"utility_packages,omitempty" yaml:"utility_packages"`
}

type PolicySecurity struct {
	BannedAPIs          []string `json:"banned_apis,omitempty" yaml:"banned_apis"`
	RequireAuthFor      []string `json:"require_auth_for,omitempty" yaml:"require_auth_for"`
	ValidationHelpers   []string `json:"validation_helpers,omitempty" yaml:"validation_helpers"`
	AuthHelpers         []string `json:"auth_helpers,omitempty" yaml:"auth_helpers"`
	SecretFieldPatterns []string `json:"secret_field_patterns,omitempty" yaml:"secret_field_patterns"`
}

type PolicyQA struct {
	RequireTestsFor []string `json:"require_tests_for,omitempty" yaml:"require_tests_for"`
}

type PolicyPerformance struct {
	HotPathTags               []string `json:"hot_path_tags,omitempty" yaml:"hot_path_tags"`
	DependencyFanoutThreshold int      `json:"dependency_fanout_threshold,omitempty" yaml:"dependency_fanout_threshold"`
	LayerSpanThreshold        int      `json:"layer_span_threshold,omitempty" yaml:"layer_span_threshold"`
	BatchHelpers              []string `json:"batch_helpers,omitempty" yaml:"batch_helpers"`
	CacheHelpers              []string `json:"cache_helpers,omitempty" yaml:"cache_helpers"`
}

type PolicyObservability struct {
	BusinessMetricPrefixes []string `json:"business_metric_prefixes,omitempty" yaml:"business_metric_prefixes"`
	TraceHelpers           []string `json:"trace_helpers,omitempty" yaml:"trace_helpers"`
}

func loadReviewPolicy(cwd string, cache *Cache) (ReviewPolicy, error) {
	path := filepath.Join(cwd, ".juju", "review-policy.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ReviewPolicy{}, nil
		}
		return ReviewPolicy{}, fmt.Errorf("read review policy %s: %w", path, err)
	}
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	if cache != nil {
		cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "policy", hash+".json"))
		var cached ReviewPolicy
		if ok, err := cache.LoadJSON(cachePath, &cached); err == nil && ok {
			return cached, nil
		}
	}
	var parsed ReviewPolicy
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return ReviewPolicy{}, fmt.Errorf("decode review policy %s: %w", path, err)
	}
	if parsed.Version == 0 {
		parsed.Version = 1
	}
	parsed.Hash = hash
	if cache != nil {
		cachePath := filepath.ToSlash(filepath.Join("artifacts", "repo", "policy", hash+".json"))
		_ = cache.SaveJSON(cachePath, &parsed)
	}
	return parsed, nil
}

func (p ReviewPolicy) active() bool {
	return p.Version > 0 && (len(p.Layers) > 0 ||
		len(p.BannedImports) > 0 ||
		len(p.Architecture.ContextWrappers) > 0 ||
		len(p.Architecture.ResourceOpeners) > 0 ||
		len(p.Architecture.ResourceClosers) > 0 ||
		len(p.Architecture.UtilityPackages) > 0 ||
		len(p.Security.BannedAPIs) > 0 ||
		len(p.Security.RequireAuthFor) > 0 ||
		len(p.Security.ValidationHelpers) > 0 ||
		len(p.Security.AuthHelpers) > 0 ||
		len(p.Security.SecretFieldPatterns) > 0 ||
		len(p.QA.RequireTestsFor) > 0 ||
		len(p.Performance.HotPathTags) > 0 ||
		p.Performance.DependencyFanoutThreshold > 0 ||
		p.Performance.LayerSpanThreshold > 0 ||
		len(p.Performance.BatchHelpers) > 0 ||
		len(p.Performance.CacheHelpers) > 0 ||
		len(p.Observability.BusinessMetricPrefixes) > 0 ||
		len(p.Observability.TraceHelpers) > 0 ||
		len(p.Wrappers) > 0)
}

func (p ReviewPolicy) allowedImportsFor(layer string) []string {
	for _, item := range p.Layers {
		if item.Name == layer {
			return item.MayImport
		}
	}
	return nil
}

func (p ReviewPolicy) importConstraint(importPath, relPath, layer string) string {
	for _, rule := range p.BannedImports {
		if rule.Package != importPath {
			continue
		}
		for _, allowed := range rule.AllowedIn {
			if allowed == layer || strings.Contains(strings.ToLower(filepath.ToSlash(relPath)), strings.ToLower(allowed)) {
				return ""
			}
		}
		return fmt.Sprintf("do not import %s outside %s", importPath, strings.Join(rule.AllowedIn, ", "))
	}
	return ""
}
