package ide

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// getDependencies uses language-specific tools to resolve package dependencies.
func getDependencies(dir, lang, pkgPath string) (*DepsInfo, error) {
	switch lang {
	case "go":
		return goListDeps(dir, pkgPath)
	case "rust":
		return cargoMetadataDeps(dir, pkgPath)
	case "typescript", "javascript":
		return npmDeps(dir, pkgPath)
	default:
		return nil, fmt.Errorf("dependencies mode not supported for %s; use grep to search import/require statements", lang)
	}
}

// goListDeps uses `go list -json` to resolve Go package dependencies.
func goListDeps(dir, pkgPath string) (*DepsInfo, error) {
	if pkgPath == "" {
		pkgPath = "./..."
	}

	result := &DepsInfo{Package: pkgPath}

	cmd := exec.Command("go", "list", "-json", pkgPath)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -json %s: %w", pkgPath, err)
	}

	decoder := json.NewDecoder(strings.NewReader(string(out)))
	for decoder.More() {
		var pkg struct {
			ImportPath string   `json:"ImportPath"`
			Imports    []string `json:"Imports"`
		}
		if err := decoder.Decode(&pkg); err != nil {
			break
		}
		if pkg.ImportPath == pkgPath || pkgPath == "./..." {
			for _, imp := range pkg.Imports {
				if !strings.Contains(imp, "/vendor/") {
					result.Imports = append(result.Imports, imp)
				}
			}
		}
	}

	if pkgPath != "./..." {
		cmd2 := exec.Command("go", "list", "-json", "./...")
		cmd2.Dir = dir
		out2, _ := cmd2.Output()
		if out2 != nil {
			decoder2 := json.NewDecoder(strings.NewReader(string(out2)))
			for decoder2.More() {
				var pkg struct {
					ImportPath string   `json:"ImportPath"`
					Imports    []string `json:"Imports"`
				}
				if decoder2.Decode(&pkg) != nil {
					break
				}
				for _, imp := range pkg.Imports {
					if imp == pkgPath {
						result.ImportedBy = append(result.ImportedBy, pkg.ImportPath)
						break
					}
				}
			}
		}
	}

	return result, nil
}

// cargoMetadataDeps uses `cargo metadata` to resolve Rust package dependencies.
func cargoMetadataDeps(dir, pkgPath string) (*DepsInfo, error) {
	cmd := exec.Command("cargo", "metadata", "--format-version=1", "--no-deps")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cargo metadata: %w", err)
	}

	var meta struct {
		Packages []struct {
			Name         string `json:"name"`
			Dependencies []struct {
				Name string `json:"name"`
			} `json:"dependencies"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		return nil, fmt.Errorf("parse cargo metadata: %w", err)
	}

	result := &DepsInfo{Package: pkgPath}
	for _, pkg := range meta.Packages {
		if pkg.Name == pkgPath || pkgPath == "" {
			for _, dep := range pkg.Dependencies {
				result.Imports = append(result.Imports, dep.Name)
			}
			if pkgPath != "" {
				break
			}
		}
		if pkgPath != "" {
			for _, dep := range pkg.Dependencies {
				if dep.Name == pkgPath {
					result.ImportedBy = append(result.ImportedBy, pkg.Name)
					break
				}
			}
		}
	}

	return result, nil
}

// npmDeps reads package.json to get JS/TS dependencies.
func npmDeps(dir, pkgPath string) (*DepsInfo, error) {
	cmd := exec.Command("node", "-e", `
		const p = require('./package.json');
		console.log(JSON.stringify({
			name: p.name,
			deps: Object.keys(p.dependencies || {}),
			devDeps: Object.keys(p.devDependencies || {})
		}));
	`)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read package.json: %w", err)
	}

	var info struct {
		Name    string   `json:"name"`
		Deps    []string `json:"deps"`
		DevDeps []string `json:"devDeps"`
	}
	if json.Unmarshal(out, &info) != nil {
		return nil, fmt.Errorf("parse package.json output")
	}

	result := &DepsInfo{
		Package: info.Name,
		Imports: append(info.Deps, info.DevDeps...),
	}
	return result, nil
}
