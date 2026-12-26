package migrate

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	wireTag  = "wireinject"
	whyorTag = "whyor"
)

var (
	wireTagWord = regexp.MustCompile(`\bwireinject\b`)
	wireSkipKey = regexp.MustCompile(`(^|\s)wire:"-"`)
)

// rewritten holds the new content of one source file. helpers is nil unless
// declarations had to leave the tagged file.
type rewritten struct {
	main    []byte
	helpers []byte
	notes   []string
}

type edit struct {
	start, end int
	text       string
}

// rewriter collects textual edits so that untouched code keeps its layout.
type rewriter struct {
	fset     *token.FileSet
	file     *ast.File
	src      []byte
	wire     string // local name of the Wire import, "" if not imported
	name     string // local name of the whyor import
	edits    []edit
	notes    []string
	problems []error
	builds   map[*ast.CallExpr]bool // Build calls in a supported injector body
	handled  map[*ast.SelectorExpr]bool
}

func rewrite(path string, src []byte) (rewritten, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return rewritten{}, fmt.Errorf("parse %s: %w", path, err)
	}
	r := &rewriter{
		fset: fset, file: file, src: src,
		builds: map[*ast.CallExpr]bool{}, handled: map[*ast.SelectorExpr]bool{},
	}
	tagged := r.constraints()
	r.imports()
	r.directives()
	r.injectors()
	ast.Inspect(file, r.visit)
	if len(r.problems) > 0 {
		return rewritten{}, errors.Join(r.problems...)
	}
	if len(r.edits) == 0 {
		return rewritten{main: src, notes: r.notes}, nil
	}
	main, err := format.Source(r.apply())
	if err != nil {
		return rewritten{}, fmt.Errorf("format migrated %s: %w", path, err)
	}
	out := rewritten{main: main, notes: r.notes}
	if !tagged {
		return out, nil
	}
	return split(path, src, out, r.name)
}

func (r *rewriter) apply() []byte {
	// An insertion goes before the replacement starting at the same offset.
	slices.SortStableFunc(r.edits, func(a, b edit) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end))
	})
	var out []byte
	last := 0
	for _, e := range r.edits {
		out = append(out, r.src[last:e.start]...)
		out = append(out, e.text...)
		last = e.end
	}
	return append(out, r.src[last:]...)
}

func (r *rewriter) offset(p token.Pos) int { return r.fset.Position(p).Offset }

func (r *rewriter) replace(from, to token.Pos, text string) {
	r.edits = append(r.edits, edit{r.offset(from), r.offset(to), text})
}

func (r *rewriter) text(n ast.Node) string { return string(r.src[r.offset(n.Pos()):r.offset(n.End())]) }

func (r *rewriter) problem(at token.Pos, format string, args ...any) {
	r.problems = append(r.problems, fmt.Errorf("%s: %s", r.fset.Position(at), fmt.Sprintf(format, args...)))
}

func (r *rewriter) note(at token.Pos, text string) {
	r.notes = append(r.notes, fmt.Sprintf("%s: %s", r.fset.Position(at), text))
}

// constraints renames the build tag and reports whether the file is excluded
// from builds that do not set it.
func (r *rewriter) constraints() bool {
	tagged := false
	for _, group := range r.file.Comments {
		if group.Pos() > r.file.Package {
			break
		}
		for _, c := range group.List {
			expr, err := constraint.Parse(c.Text)
			if err != nil || !wireTagWord.MatchString(c.Text) {
				continue
			}
			r.replace(c.Pos(), c.End(), wireTagWord.ReplaceAllString(c.Text, whyorTag))
			tagged = tagged || !expr.Eval(func(tag string) bool { return tag != wireTag })
		}
	}
	return tagged
}

func (r *rewriter) imports() {
	for _, spec := range r.file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !wirePaths[path] {
			continue
		}
		r.replace(spec.Path.Pos(), spec.Path.End(), strconv.Quote(whyorPath))
		r.wire, r.name = "wire", "whyor"
		if spec.Name == nil {
			r.checkNameFree()
			continue
		}
		if spec.Name.Name == "." {
			r.problem(spec.Pos(), "dot import of Wire is unsupported; use a named import first")
		}
		r.wire, r.name = spec.Name.Name, spec.Name.Name
	}
}

func (r *rewriter) checkNameFree() {
	ast.Inspect(r.file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == r.name {
			r.problem(id.Pos(), "identifier %s conflicts with the new import; rename it first", id.Name)
		}
		return true
	})
}

// directives points out go:generate lines, whose commands are project-specific.
func (r *rewriter) directives() {
	for _, group := range r.file.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:generate ") && strings.Contains(c.Text, "wire") {
				r.note(c.Pos(), "replace this go:generate command with: whyor gen .")
			}
		}
	}
}

// injectors turns both Wire injector bodies into panic(whyor.Build(...)).
func (r *rewriter) injectors() {
	for _, d := range r.file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil || len(fd.Body.List) == 0 {
			continue
		}
		stmt, ok := fd.Body.List[0].(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		if r.isBuild(call) {
			r.builds[call] = true
			r.replace(call.Pos(), call.Pos(), "panic(")
			r.replace(call.End(), fd.Body.List[len(fd.Body.List)-1].End(), ")")
			continue
		}
		if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "panic" || len(call.Args) != 1 || len(fd.Body.List) != 1 {
			continue
		}
		if build, ok := call.Args[0].(*ast.CallExpr); ok && r.isBuild(build) {
			r.builds[build] = true
		}
	}
}

func (r *rewriter) isBuild(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && r.isWire(sel) && sel.Sel.Name == "Build"
}

func (r *rewriter) isWire(sel *ast.SelectorExpr) bool {
	id, ok := sel.X.(*ast.Ident)
	return ok && r.wire != "" && id.Name == r.wire
}

func (r *rewriter) visit(n ast.Node) bool {
	switch v := n.(type) {
	case *ast.Field:
		r.fieldTag(v)
	case *ast.CallExpr:
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok && r.isWire(sel) {
			r.handled[sel] = true
			r.call(v, sel)
		}
	case *ast.SelectorExpr:
		if !r.isWire(v) || r.handled[v] {
			return true
		}
		if v.Sel.Name != "ProviderSet" {
			r.problem(v.Pos(), "unsupported use of wire.%s", v.Sel.Name)
			return true
		}
		r.replace(v.Pos(), v.End(), fmt.Sprintf("%s.Option", r.name))
	}
	return true
}

func (r *rewriter) fieldTag(f *ast.Field) {
	if f.Tag == nil {
		return
	}
	tag, err := strconv.Unquote(f.Tag.Value)
	if err != nil || reflect.StructTag(tag).Get("wire") != "-" {
		return
	}
	tag = wireSkipKey.ReplaceAllString(tag, `${1}whyor:"-"`)
	r.replace(f.Tag.Pos(), f.Tag.End(), fmt.Sprintf("`%s`", tag))
}

// call rewrites one Wire API call. Only the changed prefix is replaced, so
// nested declarations are rewritten by their own visit.
func (r *rewriter) call(call *ast.CallExpr, sel *ast.SelectorExpr) {
	api := sel.Sel.Name
	switch api {
	case "Build":
		if !r.builds[call] {
			r.problem(call.Pos(), "wire.Build must be the first statement of an injector")
		}
		r.rename(sel, "Build")
	case "NewSet":
		r.rename(sel, "Set")
	case "Value":
		r.rename(sel, "Value")
		r.sharedValue(call)
	case "InterfaceValue":
		r.marker(call, "Value", 2)
		r.sharedValue(call)
	case "FieldsOf":
		r.marker(call, api, 2)
	case "Struct":
		r.marker(call, api, 2)
		if len(call.Args) == 2 && r.text(call.Args[1]) == `"*"` && r.localType(call.Args[0]) {
			r.note(call.Pos(), `Struct "*" fills only exported fields in whyor; check that the struct has no injected unexported field`)
		}
	case "Bind":
		r.bind(call)
	default:
		r.problem(call.Pos(), "unsupported call to wire.%s", api)
	}
}

// sharedValue notes values whose identity Wire shares between injector calls.
func (r *rewriter) sharedValue(call *ast.CallExpr) {
	if len(call.Args) == 0 {
		return
	}
	if _, literal := call.Args[len(call.Args)-1].(*ast.BasicLit); !literal {
		r.note(call.Pos(), "Wire evaluates this value once per program, whyor at each injector call; use a package-level variable to share mutable state")
	}
}

// localType reports whether arg is new(T) with T declared in this package.
// Wire could not fill unexported fields of another package either.
func (r *rewriter) localType(arg ast.Expr) bool {
	call, ok := arg.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	_, ok = call.Args[0].(*ast.Ident)
	return ok
}

func (r *rewriter) rename(sel *ast.SelectorExpr, api string) {
	r.replace(sel.Pos(), sel.End(), fmt.Sprintf("%s.%s", r.name, api))
}

// marker turns f(new(T), rest...) into api[T](rest...).
func (r *rewriter) marker(call *ast.CallExpr, api string, minArgs int) {
	if len(call.Args) < minArgs {
		r.problem(call.Pos(), "%s needs at least %d arguments to be migrated", r.text(call.Fun), minArgs)
		return
	}
	t, ok := r.newType(call.Args[0])
	if !ok {
		return
	}
	r.replace(call.Pos(), call.Args[1].Pos(), fmt.Sprintf("%s.%s[%s](", r.name, api, t))
}

func (r *rewriter) bind(call *ast.CallExpr) {
	if len(call.Args) != 2 {
		r.problem(call.Pos(), "wire.Bind needs two arguments")
		return
	}
	iface, okIface := r.newType(call.Args[0])
	impl, okImpl := r.newType(call.Args[1])
	if !okIface || !okImpl {
		return
	}
	r.replace(call.Pos(), call.End(), fmt.Sprintf("%s.Bind[%s, %s]()", r.name, iface, impl))
}

// newType returns the source of T in new(T).
func (r *rewriter) newType(arg ast.Expr) (string, bool) {
	call, ok := arg.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		r.problem(arg.Pos(), "expected new(T)")
		return "", false
	}
	if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "new" {
		r.problem(arg.Pos(), "expected new(T)")
		return "", false
	}
	return r.text(call.Args[0]), true
}
