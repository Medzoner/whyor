// Package gen implements the whyor code generator.
package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

const (
	whyorPath = "github.com/Medzoner/whyor"
	genFile   = "whyor_gen.go"
)

// Run loads the packages matching patterns (with the "whyor" build tag) and
// generates their injectors. It returns the files that are new or changed;
// they are written to disk only if write is true. In check mode it also
// reports owned outputs in matching packages without any injectors.
func Run(dir string, patterns []string, write bool) ([]string, error) {
	outputs, err := plan(loadFast, dir, patterns, !write)
	if err != nil {
		// Export data lacks exact columns and some source diagnostics. A full
		// source load decides whether this is an error, and reports it precisely.
		outputs, err = plan(load, dir, patterns, !write)
	}
	if err != nil {
		return nil, err
	}
	changed := make([]string, len(outputs))
	for i, output := range outputs {
		changed[i] = output.path
	}
	sort.Strings(changed)
	if !write {
		return changed, nil
	}
	for _, output := range outputs {
		if err := output.write(); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// plan returns the outputs that differ from disk and, optionally, owned
// orphans, without writing them.
func plan(loader loader, dir string, patterns []string, checkOrphans bool) ([]outputFile, error) {
	pkgs, decls, err := loader(dir, patterns)
	if err != nil {
		return nil, err
	}
	var outputs []outputFile
	for _, pkg := range pkgs {
		src, err := generate(pkg, decls, options{})
		if err != nil {
			return nil, err
		}
		if len(pkg.Syntax) == 0 || (src == nil && !checkOrphans) {
			continue
		}
		out := filepath.Join(filepath.Dir(pkg.Fset.Position(pkg.Syntax[0].Pos()).Filename), genFile)
		if src == nil {
			owned, err := orphanOutput(out)
			if err != nil {
				return nil, err
			}
			if owned {
				outputs = append(outputs, outputFile{path: out})
			}
			continue
		}
		old, err := readOutput(out)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(old, src) {
			continue
		}
		outputs = append(outputs, outputFile{path: out, source: src})
	}
	return outputs, nil
}

// Show returns the matching injectors' dependency graphs as tree, mermaid, dot or JSON.
func Show(dir string, patterns []string, format string) (string, error) {
	if format != "tree" && format != "mermaid" && format != "dot" && format != "json" {
		return "", fmt.Errorf("unknown format %q (want tree, mermaid, dot or json)", format)
	}
	pkgs, decls, err := load(dir, patterns)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	document := graphDocument{Version: 1, Graphs: []injectorGraph{}}
	for _, pkg := range pkgs {
		tree, err := generate(pkg, decls, options{show: true, format: format, document: &document})
		if err != nil {
			return "", err
		}
		out.Write(tree)
	}
	if format == "json" {
		data, err := json.MarshalIndent(document, "", "  ")
		if err != nil {
			return "", fmt.Errorf("encode graph: %w", err)
		}
		return string(data) + "\n", nil
	}
	return out.String(), nil
}

// Unused lists the providers named in an injector that no injector calls.
func Unused(dir string, patterns []string) ([]string, error) {
	pkgs, decls, err := load(dir, patterns)
	if err != nil {
		return nil, err
	}
	use := &usage{declared: map[providerKey]providerDeclaration{}, used: map[providerKey]bool{}}
	for _, pkg := range pkgs {
		if _, err := generate(pkg, decls, options{use: use}); err != nil {
			return nil, err
		}
	}
	var out []string
	for key, declaration := range use.declared {
		if !use.used[key] {
			out = append(out, fmt.Sprintf("%s: provider %s is never used", declaration.position, declaration.name))
		}
	}
	sort.Strings(out)
	return out, nil
}

// usage records which providers are declared by injectors and which are called.
type usage struct {
	declared map[providerKey]providerDeclaration
	used     map[providerKey]bool
	types    typeIndex
}

type providerDeclaration struct {
	name     string
	position token.Position
}

// options tune a generate run.
type options struct {
	show     bool           // print dependency graphs instead of code
	format   string         // graph format when show is set
	use      *usage         // when set, record provider usage
	document *graphDocument // aggregate JSON graphs across packages
}

// varDecl is a package-level `var x = expr`, used to expand sets.
type varDecl struct {
	expr ast.Expr
	pkg  *packages.Package
}

func indexVars(p *packages.Package, f *ast.File, out map[token.Pos]varDecl) {
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			vs := s.(*ast.ValueSpec)
			if len(vs.Values) != len(vs.Names) {
				continue
			}
			for i, n := range vs.Names {
				out[n.Pos()] = varDecl{vs.Values[i], p}
			}
		}
	}
}

// generate returns the formatted generated file of pkg, or nil if it has no
// injector. With show it returns the dependency trees instead.
func generate(pkg *packages.Package, decls map[token.Pos]varDecl, opts options) ([]byte, error) {
	g := newFile(pkg, decls)
	g.opts = opts
	if opts.show {
		g.tree = &strings.Builder{}
	}
	for _, f := range pkg.Syntax {
		if err := generateFile(pkg, g, f); err != nil {
			return nil, err
		}
	}
	if g.tree != nil {
		return []byte(g.tree.String()), nil
	}
	if g.body.Len() == 0 {
		return nil, nil
	}
	src, err := format.Source(g.bytes())
	if err != nil {
		return nil, fmt.Errorf("%s: formatting generated code: %w", pkg.PkgPath, err)
	}
	return src, nil
}

// generateFile injects every injector declared in one source file and rejects
// stray Build calls.
func generateFile(pkg *packages.Package, g *file, f *ast.File) error {
	accepted := map[*ast.CallExpr]bool{}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		call := buildCall(pkg.TypesInfo, fd)
		if call == nil {
			continue
		}
		if err := checkInjectorBuildTag(pkg, f, fd); err != nil {
			return err
		}
		accepted[call] = true
		if err := g.injector(fd, call); err != nil {
			return err
		}
	}
	return checkStrayBuildCalls(pkg, f, accepted)
}

// checkInjectorBuildTag rejects an injector compiled into default builds.
func checkInjectorBuildTag(pkg *packages.Package, f *ast.File, fd *ast.FuncDecl) error {
	filename := pkg.Fset.Position(f.Pos()).Filename
	matches, err := build.Default.MatchFile(filepath.Dir(filename), filepath.Base(filename))
	if err != nil {
		return fmt.Errorf("evaluate build constraints in %s: %w", filename, err)
	}
	if matches {
		return fmt.Errorf("%s: injector file must be excluded from the default build with //go:build whyor", filename)
	}
	return nil
}

// checkStrayBuildCalls reports Build calls outside a recognised injector.
func checkStrayBuildCalls(pkg *packages.Package, f *ast.File, accepted map[*ast.CallExpr]bool) error {
	var declarationErr error
	ast.Inspect(f, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && !accepted[call] {
			if name, _ := api(pkg.TypesInfo, call.Fun); name == "Build" {
				declarationErr = fmt.Errorf("%s: Build must be the sole panic(whyor.Build(...)) statement of an injector", pkg.Fset.Position(call.Pos()))
			}
		}
		return declarationErr == nil
	})
	return declarationErr
}

// buildCall returns the whyor.Build call if fd's body is `panic(whyor.Build(...))`.
func buildCall(info *types.Info, fd *ast.FuncDecl) *ast.CallExpr {
	if fd.Body == nil || len(fd.Body.List) != 1 {
		return nil
	}
	es, _ := fd.Body.List[0].(*ast.ExprStmt)
	if es == nil {
		return nil
	}
	p, _ := es.X.(*ast.CallExpr)
	if p == nil || len(p.Args) != 1 {
		return nil
	}
	id, _ := p.Fun.(*ast.Ident)
	if id == nil {
		return nil
	}
	if builtin, _ := info.Uses[id].(*types.Builtin); builtin == nil || builtin.Name() != "panic" {
		return nil
	}
	c, _ := p.Args[0].(*ast.CallExpr)
	if c == nil {
		return nil
	}
	if name, _ := api(info, c.Fun); name != "Build" {
		return nil
	}
	return c
}

// functionIdent unwraps parentheses and explicit instantiation syntax.
func functionIdent(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.IndexExpr:
			e = x.X
			continue
		case *ast.IndexListExpr:
			e = x.X
			continue
		}
		break
	}
	id, _ := e.(*ast.Ident)
	if sel, ok := e.(*ast.SelectorExpr); ok {
		id = sel.Sel
	}
	if id == nil {
		return nil
	}
	return id
}

// api reports the whyor function (and its type arguments) that e refers to.
func api(info *types.Info, e ast.Expr) (string, []types.Type) {
	id := functionIdent(e)
	if id == nil {
		return "", nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != whyorPath {
		return "", nil
	}
	var targs []types.Type
	if inst, ok := info.Instances[id]; ok {
		for t := range inst.TypeArgs.Types() {
			targs = append(targs, t)
		}
	}
	return fn.Name(), targs
}
