package gen

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/packages"
)

const (
	rootMode = packages.NeedName | packages.NeedSyntax | packages.NeedTypes |
		packages.NeedTypesInfo | packages.NeedImports
	sourceMode = rootMode | packages.NeedDeps
)

// loader returns the packages matching patterns and the variables that may
// declare their provider sets.
type loader func(dir string, patterns []string) ([]*packages.Package, map[token.Pos]varDecl, error)

// load type-checks the packages and every dependency from source.
func load(dir string, patterns []string) ([]*packages.Package, map[token.Pos]varDecl, error) {
	return loadPackages(sourceMode, dir, patterns)
}

// loadFast reads dependencies from the compiler's export data, which the Go
// build cache already holds. Only the matching packages, and the packages
// declaring sets they use, are type-checked from source.
func loadFast(dir string, patterns []string) ([]*packages.Package, map[token.Pos]varDecl, error) {
	pkgs, decls, err := loadPackages(rootMode, dir, patterns)
	if err != nil {
		return nil, nil, err
	}
	roots := map[string]bool{}
	for _, pkg := range pkgs {
		roots[pkg.ID] = true
	}
	// A set can refer to a set of yet another package, hence the rounds. Each
	// one must add a package, so the import graph bounds the loop.
	extra := map[string]bool{}
	for {
		missing := missingSets(pkgs)
		if len(missing) == 0 {
			break
		}
		known := len(extra)
		maps.Copy(extra, missing)
		if len(extra) == known {
			return nil, nil, fmt.Errorf("load provider sets from source: %q", slices.Sorted(maps.Keys(missing)))
		}
		pkgs, decls, err = loadPackages(rootMode, dir, slices.Concat(patterns, slices.Sorted(maps.Keys(extra))))
		if err != nil {
			return nil, nil, err
		}
	}
	pkgs = slices.DeleteFunc(pkgs, func(p *packages.Package) bool { return !roots[p.ID] })
	return pkgs, decls, nil
}

// missingSets returns the import paths of sets used by pkgs but declared in
// packages whose source is not loaded.
func missingSets(pkgs []*packages.Package) map[string]bool {
	loaded := map[string]bool{}
	for _, pkg := range pkgs {
		loaded[pkg.PkgPath] = true
	}
	missing := map[string]bool{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Syntax {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if name, _ := api(pkg.TypesInfo, call.Fun); name == "" || name == "Value" {
					return true
				}
				for _, path := range setPackages(pkg.TypesInfo, call.Args) {
					missing[path] = !loaded[path]
				}
				return true
			})
		}
	}
	maps.DeleteFunc(missing, func(_ string, absent bool) bool { return !absent })
	return missing
}

// setPackages returns the import paths of the variables among args.
func setPackages(info *types.Info, args []ast.Expr) []string {
	var paths []string
	for _, arg := range args {
		id := functionIdent(arg)
		if id == nil {
			continue
		}
		if v, ok := info.Uses[id].(*types.Var); ok && v.Pkg() != nil {
			paths = append(paths, v.Pkg().Path())
		}
	}
	return paths
}

// loadPackages loads with the "whyor" tag and indexes package-level variables.
func loadPackages(mode packages.LoadMode, dir string, patterns []string) ([]*packages.Package, map[token.Pos]varDecl, error) {
	pkgs, err := packages.Load(&packages.Config{
		Mode:       mode,
		Dir:        dir,
		BuildFlags: []string{"-tags=whyor"},
	}, patterns...)
	if err != nil {
		return nil, nil, fmt.Errorf("load Go packages %q in %s: %w", patterns, dir, err)
	}
	decls := map[token.Pos]varDecl{}
	var loadErr error
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		if loadErr == nil && len(p.Errors) > 0 {
			loadErr = fmt.Errorf("type-check package %s: %w", p.PkgPath, p.Errors[0])
		}
		for _, f := range p.Syntax {
			indexVars(p, f, decls)
		}
	})
	return pkgs, decls, loadErr
}
