package ide

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LanguageProfile describes a detected language in a project.
type LanguageProfile struct {
	Language   string  `json:"language"`
	FileCount  int     `json:"file_count"`
	Percentage float64 `json:"percentage"` // 0-100
	Major      bool    `json:"major"`      // true if above threshold
	HasMarker  bool    `json:"has_marker"` // has build system marker (go.mod, Cargo.toml, etc.)
}

// ProjectProfile describes all languages found in a project.
type ProjectProfile struct {
	RootDir    string            `json:"root_dir"`
	TotalFiles int               `json:"total_files"`
	Languages  []LanguageProfile `json:"languages"`
	MajorLangs []string          `json:"major_languages"` // languages above threshold
	MinorLangs []string          `json:"minor_languages"` // languages below threshold
}

// MajorLanguageThreshold is the minimum percentage for a language to be
// considered "major" and get a dedicated LSP container. Languages below
// this threshold use AI fallback.
const MajorLanguageThreshold = 5.0 // 5%

// languageExtMap maps file extensions to language names.
var languageExtMap = map[string]string{
	".go":    "go",
	".rs":    "rust",
	".py":    "python",
	".pyw":   "python",
	".js":    "javascript",
	".jsx":   "javascript",
	".mjs":   "javascript",
	".ts":    "typescript",
	".tsx":   "typescript",
	".java":  "java",
	".kt":    "kotlin",
	".kts":   "kotlin",
	".rb":    "ruby",
	".c":     "c",
	".h":     "c",
	".cpp":   "cpp",
	".cc":    "cpp",
	".cxx":   "cpp",
	".hpp":   "cpp",
	".hxx":   "cpp",
	".cs":    "csharp",
	".swift": "swift",
	".scala": "scala",
	".lua":   "lua",
	".php":   "php",
	".zig":   "zig",
	".nim":   "nim",
	".dart":  "dart",
	".ex":    "elixir",
	".exs":   "elixir",
	".r":     "r",
	".R":     "r",
}

// buildMarkerMap maps build system marker files to their languages.
var buildMarkerMap = map[string]string{
	"go.mod":           "go",
	"go.sum":           "go",
	"Cargo.toml":       "rust",
	"Cargo.lock":       "rust",
	"package.json":     "javascript", // could be TS, resolved below
	"tsconfig.json":    "typescript",
	"setup.py":         "python",
	"pyproject.toml":   "python",
	"requirements.txt": "python",
	"Pipfile":          "python",
	"pom.xml":          "java",
	"build.gradle":     "java",
	"build.gradle.kts": "kotlin",
	"Gemfile":          "ruby",
	"Makefile":         "c", // weak signal
	"CMakeLists.txt":   "cpp",
	"meson.build":      "c", // weak signal
	"Package.swift":    "swift",
	"build.sbt":        "scala",
	"mix.exs":          "elixir",
	"pubspec.yaml":     "dart",
	"build.zig":        "zig",
}

// skipDirs are directories to skip during scanning.
var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"target":       true,
	"build":        true,
	"dist":         true,
	".idea":        true,
	".vscode":      true,
	"__pycache__":  true,
	".tox":         true,
	".venv":        true,
	"venv":         true,
}

// DiscoverProject scans a directory and builds a profile of all languages present,
// classifying them as major or minor based on file count proportion.
func DiscoverProject(rootDir string) (*ProjectProfile, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}

	// Count files per language
	counts := map[string]int{}
	totalFiles := 0

	err = filepath.Walk(absRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}

		// Skip hidden and known non-source directories
		if info.IsDir() {
			base := filepath.Base(path)
			if strings.HasPrefix(base, ".") && path != absRoot {
				return filepath.SkipDir
			}
			if skipDirs[base] {
				return filepath.SkipDir
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if lang, ok := languageExtMap[ext]; ok {
			counts[lang]++
			totalFiles++
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if totalFiles == 0 {
		return &ProjectProfile{RootDir: absRoot}, nil
	}

	// Detect build markers
	markers := map[string]bool{}
	for marker, lang := range buildMarkerMap {
		if _, err := os.Stat(filepath.Join(absRoot, marker)); err == nil {
			markers[lang] = true
		}
	}

	// If tsconfig.json present and package.json present, promote TS over JS
	if markers["typescript"] && markers["javascript"] {
		// TS project that happens to have package.json — JS files might be configs
		// Boost TS if it has significant files
		if counts["typescript"] > 0 {
			markers["javascript"] = false
		}
	}

	// Build profiles
	var langs []LanguageProfile
	for lang, count := range counts {
		pct := float64(count) / float64(totalFiles) * 100
		major := pct >= MajorLanguageThreshold || markers[lang]
		langs = append(langs, LanguageProfile{
			Language:   lang,
			FileCount:  count,
			Percentage: pct,
			Major:      major,
			HasMarker:  markers[lang],
		})
	}

	// Sort by file count descending
	sort.Slice(langs, func(i, j int) bool {
		return langs[i].FileCount > langs[j].FileCount
	})

	// Build major/minor lists
	var majorLangs, minorLangs []string
	for _, l := range langs {
		if l.Major {
			majorLangs = append(majorLangs, l.Language)
		} else {
			minorLangs = append(minorLangs, l.Language)
		}
	}

	return &ProjectProfile{
		RootDir:    absRoot,
		TotalFiles: totalFiles,
		Languages:  langs,
		MajorLangs: majorLangs,
		MinorLangs: minorLangs,
	}, nil
}

// IsMajorLanguage checks if a language is major in the given profile.
func (p *ProjectProfile) IsMajorLanguage(lang string) bool {
	for _, l := range p.Languages {
		if l.Language == lang {
			return l.Major
		}
	}
	return false
}

// PrimaryLanguage returns the language with the most files.
func (p *ProjectProfile) PrimaryLanguage() string {
	if len(p.Languages) == 0 {
		return "unknown"
	}
	return p.Languages[0].Language
}
