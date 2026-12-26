package migrate

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/packages"
)

// split moves ordinary declarations out of the tagged file. Wire copies them
// into its output; whyor calls them, so normal builds must compile them.
func split(path string, original []byte, out rewritten, name string) (rewritten, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, out.main, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return rewritten{}, fmt.Errorf("parse migrated %s: %w", path, err)
	}
	var body, rest bytes.Buffer
	last := 0
	for _, c := range movable(file, name) {
		start, end := fset.Position(c.start).Offset, fset.Position(c.end).Offset
		rest.Write(out.main[last:start])
		body.WriteString(c.prefix)
		body.Write(out.main[start:end])
		body.WriteString(c.suffix)
		body.WriteString("\n\n")
		last = end
	}
	rest.Write(out.main[last:])
	if body.Len() > 0 && !onlyWhyorTag(file) {
		return rewritten{}, fmt.Errorf("%s: helpers next to injectors must move to another file, but its build constraint has other tags; move them first", path)
	}

	before, err := qualifiers(path, original)
	if err != nil {
		return rewritten{}, err
	}
	after, err := qualifiers(path, rest.Bytes())
	if err != nil {
		return rewritten{}, err
	}
	delete(before, "wire") // renamed, not dropped
	dropped := map[string]bool{}
	for q := range before {
		dropped[q] = !after[q]
	}
	if body.Len() == 0 && !anyTrue(dropped) {
		return out, nil
	}
	names, err := importNames(filepath.Dir(path), file)
	if err != nil {
		return rewritten{}, err
	}
	if out.main, err = pruneImports(path, rest.Bytes(), names, dropped); err != nil {
		return rewritten{}, err
	}
	if body.Len() == 0 {
		return out, nil
	}
	out.helpers, err = helperFile(path, file, body.String(), names)
	return out, err
}

func anyTrue(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}

// chunk is a declaration to move. prefix and suffix restore the
// keyword of a specification taken out of a group.
type chunk struct {
	start, end token.Pos
	prefix     string
	suffix     string
}

// movable returns the declarations that do not depend on the whyor API.
func movable(file *ast.File, name string) []chunk {
	bound := boundVars(file, name)
	var chunks []chunk
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && !selectors(fd)[name] {
			chunks = append(chunks, withComments(fd, fd.Doc, nil))
		}
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok != token.IMPORT {
			chunks = append(chunks, movableSpecs(gd, bound)...)
		}
	}
	return chunks
}

func movableSpecs(gd *ast.GenDecl, bound map[*ast.ValueSpec]bool) []chunk {
	var chunks []chunk
	var comment *ast.CommentGroup
	for _, s := range gd.Specs {
		v, ok := s.(*ast.ValueSpec)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		comment = v.Comment
		if bound[v] {
			continue
		}
		c := withComments(v, v.Doc, v.Comment)
		c.prefix, c.suffix = "var (\n", "\n)"
		chunks = append(chunks, c)
	}
	if gd.Tok != token.VAR || len(chunks) == len(gd.Specs) {
		if gd.Lparen.IsValid() {
			comment = nil
		}
		return []chunk{withComments(gd, gd.Doc, comment)}
	}
	return chunks
}

func withComments(n ast.Node, doc, trailing *ast.CommentGroup) chunk {
	c := chunk{start: n.Pos(), end: n.End()}
	if doc != nil {
		c.start = doc.Pos()
	}
	if trailing != nil {
		c.end = trailing.End()
	}
	return c
}

// boundVars returns the variables using the whyor API, directly or through
// another such variable.
func boundVars(file *ast.File, name string) map[*ast.ValueSpec]bool {
	var specs []*ast.ValueSpec
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			specs = append(specs, s.(*ast.ValueSpec))
		}
	}
	bound := map[*ast.ValueSpec]bool{}
	names := map[string]bool{name: true}
	for grown := true; grown; {
		grown = false
		for _, s := range specs {
			if bound[s] || !uses(s, names) {
				continue
			}
			bound[s], grown = true, true
			for _, id := range s.Names {
				names[id.Name] = true
			}
		}
	}
	return bound
}

func uses(n ast.Node, names map[string]bool) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && names[id.Name]
		return !found
	})
	return found
}

func onlyWhyorTag(file *ast.File) bool {
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, c := range group.List {
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				continue
			}
			if tag, ok := expr.(*constraint.TagExpr); !ok || tag.Tag != whyorTag {
				return false
			}
		}
	}
	return true
}

// selectors returns the identifiers used as X in X.Name below n.
func selectors(n ast.Node) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	return used
}

func qualifiers(path string, src []byte) (map[string]bool, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse migrated %s: %w", path, err)
	}
	return selectors(file), nil
}

// importNames maps import paths to local names, asking the go command for the
// packages imported without an explicit name.
func importNames(dir string, file *ast.File) (map[string]string, error) {
	names := map[string]string{whyorPath: "whyor"}
	var unknown []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("read import %s: %w", spec.Path.Value, err)
		}
		if spec.Name != nil {
			names[path] = spec.Name.Name
			continue
		}
		if path != whyorPath {
			unknown = append(unknown, path)
		}
	}
	if len(unknown) == 0 {
		return names, nil
	}
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName, Dir: dir}, unknown...)
	if err != nil {
		return nil, fmt.Errorf("resolve import names in %s: %w", dir, err)
	}
	for _, pkg := range pkgs {
		names[pkg.PkgPath] = pkg.Name
	}
	for _, path := range unknown {
		if names[path] == "" {
			return nil, fmt.Errorf("resolve the package name of import %q in %s: run go mod download, or name the import", path, dir)
		}
	}
	return names, nil
}

func pruneImports(path string, src []byte, names map[string]string, dropped map[string]bool) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse migrated %s: %w", path, err)
	}
	for importPath, name := range names {
		if !dropped[name] || importPath == whyorPath {
			continue
		}
		// Exactly one of the two spellings is present in the file.
		_ = astutil.DeleteImport(fset, file, importPath) || astutil.DeleteNamedImport(fset, file, name, importPath)
	}
	var out bytes.Buffer
	if err := format.Node(&out, fset, file); err != nil {
		return nil, fmt.Errorf("format migrated %s: %w", path, err)
	}
	return out.Bytes(), nil
}

func helperFile(path string, file *ast.File, body string, names map[string]string) ([]byte, error) {
	used, err := qualifiers(path, fmt.Appendf(nil, "package p\n\n%s", body))
	if err != nil {
		return nil, err
	}
	var imports strings.Builder
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("read import %s: %w", spec.Path.Value, err)
		}
		if !used[names[importPath]] {
			continue
		}
		local := ""
		if spec.Name != nil {
			local = spec.Name.Name
		}
		fmt.Fprintf(&imports, "\t%s %s\n", local, spec.Path.Value)
	}
	block := ""
	if imports.Len() > 0 {
		block = fmt.Sprintf("import (\n%s)\n\n", imports.String())
	}
	src, err := format.Source(fmt.Appendf(nil, "package %s\n\n%s%s", file.Name.Name, block, body))
	if err != nil {
		return nil, fmt.Errorf("format helpers of %s: %w", path, err)
	}
	return src, nil
}
