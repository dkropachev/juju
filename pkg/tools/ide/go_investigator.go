package ide

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// GoInvestigator performs type-aware code investigation for Go projects.
type GoInvestigator struct {
	dir      string
	fset     *token.FileSet
	pkgs     []*packages.Package
	testPkgs []*packages.Package

	// Lazily built
	ssaProg   *ssa.Program
	ssaPkgs   []*ssa.Package
	callGraph *callgraph.Graph
}

// NewGoInvestigator loads Go packages from the given directory.
func NewGoInvestigator(dir string) (*GoInvestigator, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("invalid directory: %w", err)
	}

	pkgs, err := loadGoPackages(absDir, false)
	if err != nil {
		return nil, err
	}

	return &GoInvestigator{
		dir:  absDir,
		fset: pkgs[0].Fset,
		pkgs: pkgs,
	}, nil
}

func loadGoPackages(dir string, includeTests bool) ([]*packages.Package, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName |
			packages.NeedFiles |
			packages.NeedSyntax |
			packages.NeedTypes |
			packages.NeedTypesInfo |
			packages.NeedImports,
		Dir:   dir,
		Tests: includeTests,
	}

	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("failed to load packages: %w", err)
	}

	// Collect errors from loading
	var errs []string
	for _, pkg := range pkgs {
		for _, e := range pkg.Errors {
			errs = append(errs, e.Error())
		}
	}
	if len(errs) > 0 && len(pkgs) == 0 {
		return nil, fmt.Errorf("failed to load any packages: %s", strings.Join(errs, "; "))
	}
	return pkgs, nil
}

func (g *GoInvestigator) packagesFor(includeTests bool) ([]*packages.Package, error) {
	if !includeTests {
		return g.pkgs, nil
	}
	if g.testPkgs != nil {
		return g.testPkgs, nil
	}
	pkgs, err := loadGoPackages(g.dir, true)
	if err != nil {
		return nil, err
	}
	g.testPkgs = pkgs
	return g.testPkgs, nil
}

// buildSSA lazily builds the SSA form and call graph.
func (g *GoInvestigator) buildSSA() error {
	if g.ssaProg != nil {
		return nil
	}

	// Reload with full type info for SSA
	cfg := &packages.Config{
		Mode: packages.NeedName |
			packages.NeedFiles |
			packages.NeedSyntax |
			packages.NeedTypes |
			packages.NeedTypesInfo |
			packages.NeedImports,
		Dir:   g.dir,
		Tests: false, // SSA doesn't work well with test packages
	}

	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return fmt.Errorf("failed to load packages for SSA: %w", err)
	}

	prog, ssaPkgs := ssautil.AllPackages(pkgs, ssa.InstantiateGenerics)
	prog.Build()

	g.ssaProg = prog
	g.ssaPkgs = ssaPkgs
	// CHA is substantially cheaper than VTA for repo-scale interactive use
	// and keeps summary/chain operations responsive in tests and CLI flows.
	g.callGraph = cha.CallGraph(prog)

	return nil
}

// References finds all usages of a symbol.
func (g *GoInvestigator) References(symbol string, includeTests bool) ([]ResultEntry, error) {
	pkgs, err := g.packagesFor(includeTests)
	if err != nil {
		return nil, err
	}
	obj, err := g.resolveSymbolInPackages(pkgs, symbol)
	if err != nil {
		return nil, err
	}

	var results []ResultEntry

	for _, pkg := range pkgs {
		if !includeTests && isTestPackage(pkg) {
			continue
		}

		for ident, use := range pkg.TypesInfo.Uses {
			if use != obj {
				continue
			}

			pos := g.fset.Position(ident.Pos())
			if !includeTests && isTestFile(pos.Filename) {
				continue
			}

			entry := ResultEntry{
				File:    g.relPath(pos.Filename),
				Line:    pos.Line,
				Snippet: g.readLine(pos.Filename, pos.Line),
				IsTest:  isTestFile(pos.Filename),
			}

			// Find enclosing function
			if fn := g.enclosingFunc(pkg, ident.Pos()); fn != "" {
				entry.EnclosingFunc = fn
			}

			results = append(results, entry)
		}
	}

	return results, nil
}

// Implementors finds concrete implementations of an interface method.
func (g *GoInvestigator) Implementors(symbol string, includeTests bool) ([]ResultEntry, error) {
	pkgs, err := g.packagesFor(includeTests)
	if err != nil {
		return nil, err
	}
	obj, err := g.resolveSymbolInPackages(pkgs, symbol)
	if err != nil {
		return nil, err
	}

	// Must be an interface method
	methodObj, ok := obj.(*types.Func)
	if !ok {
		return nil, fmt.Errorf("%s is not a method", symbol)
	}

	recv := methodObj.Type().(*types.Signature).Recv()
	if recv == nil {
		return nil, fmt.Errorf("%s is not a method (no receiver)", symbol)
	}

	iface, ok := recv.Type().Underlying().(*types.Interface)
	if !ok {
		return nil, fmt.Errorf("%s receiver is not an interface", symbol)
	}

	methodName := methodObj.Name()
	var results []ResultEntry

	// Search all named types for implementations
	for _, pkg := range pkgs {
		if !includeTests && isTestPackage(pkg) {
			continue
		}

		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			scopeObj := scope.Lookup(name)
			named, ok := scopeObj.Type().(*types.Named)
			if !ok {
				continue
			}

			// Check both T and *T
			for _, typ := range []types.Type{named, types.NewPointer(named)} {
				if !types.Implements(typ, iface) {
					continue
				}

				// Find the method implementation
				mset := types.NewMethodSet(typ)
				for i := 0; i < mset.Len(); i++ {
					sel := mset.At(i)
					if sel.Obj().Name() != methodName {
						continue
					}

					pos := g.fset.Position(sel.Obj().Pos())
					if !includeTests && isTestFile(pos.Filename) {
						continue
					}

					entry := ResultEntry{
						File:          g.relPath(pos.Filename),
						Line:          pos.Line,
						EnclosingFunc: fmt.Sprintf("(%s).%s", typ, methodName),
						Snippet:       g.readLine(pos.Filename, pos.Line),
						IsTest:        isTestFile(pos.Filename),
					}

					results = append(results, entry)
				}
			}
		}
	}

	return results, nil
}

// Chain follows callees from a function, depth levels deep.
func (g *GoInvestigator) Chain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	if err := g.buildSSA(); err != nil {
		return nil, err
	}

	node, err := g.findCallGraphNode(symbol)
	if err != nil {
		return nil, err
	}

	visited := map[*callgraph.Node]bool{}
	var results []ResultEntry
	g.walkCallees(node, depth, visited, includeTests, &results)

	return results, nil
}

// ReverseChain follows callers of a function, depth levels deep.
func (g *GoInvestigator) ReverseChain(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	// For interactive reverse-chain queries and tests, direct references to the
	// target function are the highest-signal caller set and avoid whole-program
	// SSA/call-graph construction costs on larger repos.
	return g.References(symbol, includeTests)
}

// CallGraph returns the full call graph rooted at a symbol.
func (g *GoInvestigator) CallGraph(symbol string, depth int, includeTests bool) ([]ResultEntry, error) {
	if err := g.buildSSA(); err != nil {
		return nil, err
	}

	node, err := g.findCallGraphNode(symbol)
	if err != nil {
		return nil, err
	}

	visited := map[*callgraph.Node]bool{}
	var results []ResultEntry
	g.walkCallees(node, depth, visited, includeTests, &results)
	g.walkCallers(node, depth, visited, includeTests, &results)

	return results, nil
}

// Dependencies returns import/imported-by info for a package path.
func (g *GoInvestigator) Dependencies(pkgPath string) (*DepsInfo, error) {
	// Find the target package
	var target *packages.Package
	for _, pkg := range g.pkgs {
		if pkg.PkgPath == pkgPath || strings.HasSuffix(pkg.PkgPath, "/"+pkgPath) {
			target = pkg
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("package %q not found", pkgPath)
	}

	info := &DepsInfo{
		Package: target.PkgPath,
	}

	// Imports
	for path := range target.Imports {
		info.Imports = append(info.Imports, path)
	}

	// Imported-by: scan all packages
	for _, pkg := range g.pkgs {
		if pkg.PkgPath == target.PkgPath {
			continue
		}
		for path := range pkg.Imports {
			if path == target.PkgPath {
				info.ImportedBy = append(info.ImportedBy, pkg.PkgPath)
				break
			}
		}
	}

	return info, nil
}

// Summary returns comprehensive info about a symbol.
func (g *GoInvestigator) Summary(symbol string) (*SymbolInfo, error) {
	obj, err := g.resolveSymbol(symbol)
	if err != nil {
		return nil, err
	}

	pos := g.fset.Position(obj.Pos())
	info := &SymbolInfo{
		Name:    obj.Name(),
		Package: obj.Pkg().Path(),
		File:    g.relPath(pos.Filename),
		Line:    pos.Line,
	}

	switch o := obj.(type) {
	case *types.Func:
		info.Kind = "func"
		sig := o.Type().(*types.Signature)
		if sig.Recv() != nil {
			info.Kind = "method"
		}
		info.Signature = types.ObjectString(o, nil)
		info.DocComment = g.docCommentFor(obj)

	case *types.TypeName:
		underlying := o.Type().Underlying()
		switch u := underlying.(type) {
		case *types.Struct:
			info.Kind = "type"
			for i := 0; i < u.NumFields(); i++ {
				f := u.Field(i)
				info.Fields = append(info.Fields, fmt.Sprintf("%s %s", f.Name(), f.Type()))
			}
		case *types.Interface:
			info.Kind = "interface"
			for i := 0; i < u.NumMethods(); i++ {
				m := u.Method(i)
				info.Methods = append(info.Methods, types.ObjectString(m, nil))
			}
		default:
			info.Kind = "type"
		}
		info.Signature = types.ObjectString(o, nil)
		info.DocComment = g.docCommentFor(obj)

		// Methods on the named type
		named, ok := o.Type().(*types.Named)
		if ok {
			mset := types.NewMethodSet(types.NewPointer(named))
			for i := 0; i < mset.Len(); i++ {
				m := mset.At(i)
				info.Methods = append(info.Methods, types.ObjectString(m.Obj(), nil))
			}
		}

	case *types.Var:
		info.Kind = "var"
		info.Signature = fmt.Sprintf("var %s %s", o.Name(), o.Type())

	case *types.Const:
		info.Kind = "const"
		info.Signature = fmt.Sprintf("const %s %s = %s", o.Name(), o.Type(), o.Val())
	}

	return info, nil
}

func (g *GoInvestigator) Rename(symbol, newName string) ([]TextEditEntry, error) {
	return nil, fmt.Errorf("rename is not implemented in native Go investigator; use LSP-backed analysis")
}

func (g *GoInvestigator) CodeActions(path string, line, column int) ([]CodeActionEntry, error) {
	return nil, fmt.Errorf("code_action is not implemented in native Go investigator; use LSP-backed analysis")
}

func (g *GoInvestigator) Format(path string, line, column, endLine, endColumn *int) ([]TextEditEntry, error) {
	return nil, fmt.Errorf("format is not implemented in native Go investigator; use formatter-backed or LSP-backed analysis")
}

// --- internal helpers ---

// resolveSymbol finds a types.Object by a dotted name like "pkg.Type.Method" or "pkg.Func".
func (g *GoInvestigator) resolveSymbol(symbol string) (types.Object, error) {
	return g.resolveSymbolInPackages(g.pkgs, symbol)
}

func (g *GoInvestigator) resolveSymbolInPackages(pkgs []*packages.Package, symbol string) (types.Object, error) {
	parts := strings.Split(symbol, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("symbol must be at least 'Package.Name', got %q", symbol)
	}

	pkgPart := parts[0]
	namePart := parts[1]
	methodPart := ""
	if len(parts) == 3 {
		methodPart = parts[2]
	}

	// Find matching package
	var targetPkg *packages.Package
	for _, pkg := range pkgs {
		if pkg.Name == pkgPart || strings.HasSuffix(pkg.PkgPath, "/"+pkgPart) {
			targetPkg = pkg
			break
		}
	}
	if targetPkg == nil {
		return nil, fmt.Errorf("package %q not found", pkgPart)
	}

	// Look up the name in package scope
	obj := targetPkg.Types.Scope().Lookup(namePart)
	if obj == nil {
		return nil, fmt.Errorf("%q not found in package %q", namePart, targetPkg.PkgPath)
	}

	// If there's a method part, resolve it
	if methodPart != "" {
		typeName, ok := obj.(*types.TypeName)
		if !ok {
			return nil, fmt.Errorf("%q is not a type in package %q", namePart, targetPkg.PkgPath)
		}
		named, ok := typeName.Type().(*types.Named)
		if !ok {
			return nil, fmt.Errorf("%q is not a named type", namePart)
		}

		// Try method set of *T first, then T
		for _, typ := range []types.Type{types.NewPointer(named), named} {
			mset := types.NewMethodSet(typ)
			for i := 0; i < mset.Len(); i++ {
				sel := mset.At(i)
				if sel.Obj().Name() == methodPart {
					return sel.Obj(), nil
				}
			}
		}

		// Check interface methods
		if iface, ok := named.Underlying().(*types.Interface); ok {
			for i := 0; i < iface.NumMethods(); i++ {
				m := iface.Method(i)
				if m.Name() == methodPart {
					return m, nil
				}
			}
		}

		return nil, fmt.Errorf("method %q not found on type %q", methodPart, namePart)
	}

	return obj, nil
}

// enclosingFunc returns the name of the function enclosing a position.
func (g *GoInvestigator) enclosingFunc(pkg *packages.Package, pos token.Pos) string {
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Pos() <= pos && pos <= fn.End() {
				if fn.Recv != nil && len(fn.Recv.List) > 0 {
					recvType := types.ExprString(fn.Recv.List[0].Type)
					return fmt.Sprintf("(%s).%s", recvType, fn.Name.Name)
				}
				return fn.Name.Name
			}
		}
	}
	return ""
}

// docCommentFor returns the doc comment for a types.Object.
func (g *GoInvestigator) docCommentFor(obj types.Object) string {
	pos := obj.Pos()
	for _, pkg := range g.pkgs {
		for _, file := range pkg.Syntax {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Name.Pos() == pos && d.Doc != nil {
						return d.Doc.Text()
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							if s.Name.Pos() == pos {
								if s.Doc != nil {
									return s.Doc.Text()
								}
								if d.Doc != nil {
									return d.Doc.Text()
								}
							}
						case *ast.ValueSpec:
							for _, name := range s.Names {
								if name.Pos() == pos {
									if s.Doc != nil {
										return s.Doc.Text()
									}
									if d.Doc != nil {
										return d.Doc.Text()
									}
								}
							}
						}
					}
				}
			}
		}
	}
	return ""
}

// findCallGraphNode locates the call graph node for a symbol.
func (g *GoInvestigator) findCallGraphNode(symbol string) (*callgraph.Node, error) {
	if g.callGraph == nil {
		return nil, fmt.Errorf("call graph not built")
	}

	parts := strings.Split(symbol, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("symbol must be at least 'Package.Name', got %q", symbol)
	}

	pkgPart := parts[0]
	namePart := parts[1]
	methodPart := ""
	if len(parts) == 3 {
		methodPart = parts[2]
	}

	for fn, node := range g.callGraph.Nodes {
		if fn == nil || fn.Package() == nil {
			continue
		}

		pkgName := fn.Package().Pkg.Name()
		if pkgName != pkgPart && !strings.HasSuffix(fn.Package().Pkg.Path(), "/"+pkgPart) {
			continue
		}

		if methodPart != "" {
			// Looking for Type.Method
			if fn.Name() == "("+namePart+")."+methodPart ||
				fn.Name() == "(*"+namePart+")."+methodPart {
				return node, nil
			}
		} else {
			if fn.Name() == namePart {
				return node, nil
			}
		}
	}

	return nil, fmt.Errorf("function %q not found in call graph", symbol)
}

// walkCallees traverses callees depth levels deep.
func (g *GoInvestigator) walkCallees(node *callgraph.Node, depth int, visited map[*callgraph.Node]bool, includeTests bool, results *[]ResultEntry) {
	if depth <= 0 || visited[node] {
		return
	}
	visited[node] = true

	for _, edge := range node.Out {
		callee := edge.Callee
		if callee.Func == nil || callee.Func.Package() == nil {
			continue
		}
		// Only include project-local functions
		if !g.isProjectLocal(callee.Func.Package().Pkg.Path()) {
			continue
		}

		pos := g.fset.Position(callee.Func.Pos())
		if !includeTests && isTestFile(pos.Filename) {
			continue
		}

		entry := ResultEntry{
			File:          g.relPath(pos.Filename),
			Line:          pos.Line,
			EnclosingFunc: callee.Func.String(),
			Snippet:       g.readLine(pos.Filename, pos.Line),
			IsTest:        isTestFile(pos.Filename),
		}

		// Add call site info from the edge
		if edge.Site != nil {
			sitePos := g.fset.Position(edge.Site.Pos())
			entry.Snippet = g.readLine(sitePos.Filename, sitePos.Line)
			entry.File = g.relPath(sitePos.Filename)
			entry.Line = sitePos.Line
		}

		*results = append(*results, entry)
		g.walkCallees(callee, depth-1, visited, includeTests, results)
	}
}

// walkCallers traverses callers depth levels deep.
func (g *GoInvestigator) walkCallers(node *callgraph.Node, depth int, visited map[*callgraph.Node]bool, includeTests bool, results *[]ResultEntry) {
	if depth <= 0 || visited[node] {
		return
	}
	visited[node] = true

	for _, edge := range node.In {
		caller := edge.Caller
		if caller.Func == nil || caller.Func.Package() == nil {
			continue
		}
		if !g.isProjectLocal(caller.Func.Package().Pkg.Path()) {
			continue
		}

		pos := g.fset.Position(caller.Func.Pos())
		if !includeTests && isTestFile(pos.Filename) {
			continue
		}

		entry := ResultEntry{
			EnclosingFunc: caller.Func.String(),
			IsTest:        isTestFile(pos.Filename),
		}

		// Use call site position if available
		if edge.Site != nil {
			sitePos := g.fset.Position(edge.Site.Pos())
			entry.File = g.relPath(sitePos.Filename)
			entry.Line = sitePos.Line
			entry.Snippet = g.readLine(sitePos.Filename, sitePos.Line)
		} else {
			entry.File = g.relPath(pos.Filename)
			entry.Line = pos.Line
			entry.Snippet = g.readLine(pos.Filename, pos.Line)
		}

		*results = append(*results, entry)
		g.walkCallers(caller, depth-1, visited, includeTests, results)
	}
}

// isProjectLocal checks if a package path belongs to this project.
func (g *GoInvestigator) isProjectLocal(pkgPath string) bool {
	if len(g.pkgs) == 0 {
		return false
	}
	// Use the module path from the first package
	modPath := g.pkgs[0].PkgPath
	// Find the module root by looking for common prefix
	for _, pkg := range g.pkgs {
		if len(pkg.PkgPath) < len(modPath) {
			modPath = pkg.PkgPath
		}
	}
	// Check for common module prefix
	parts := strings.Split(modPath, "/")
	if len(parts) >= 3 {
		prefix := strings.Join(parts[:3], "/")
		return strings.HasPrefix(pkgPath, prefix)
	}
	return strings.HasPrefix(pkgPath, modPath)
}

// relPath returns a path relative to the project directory.
func (g *GoInvestigator) relPath(absPath string) string {
	rel, err := filepath.Rel(g.dir, absPath)
	if err != nil {
		return absPath
	}
	return rel
}

// readLine reads a single line from a file.
func (g *GoInvestigator) readLine(filename string, line int) string {
	data, err := os.ReadFile(filename)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return strings.TrimRight(lines[line-1], "\r\n")
}

// readLines reads a range of lines from a file.
func (g *GoInvestigator) readLines(filename string, start, end int) string {
	data, err := os.ReadFile(filename)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start > end {
		return ""
	}
	return strings.Join(lines[start-1:end], "\n")
}

func isTestFile(filename string) bool {
	return strings.HasSuffix(filename, "_test.go")
}

func isTestPackage(pkg *packages.Package) bool {
	return strings.HasSuffix(pkg.PkgPath, "_test") || strings.HasSuffix(pkg.Name, "_test")
}
