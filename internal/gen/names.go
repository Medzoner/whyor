package gen

import (
	"fmt"
	"go/token"
	"go/types"
	"strings"
	"unicode"
)

// Imports must not acquire names every injector needs for itself.
func generatedName(name string) bool { return name == "err" || name == "_cleanupCtx" }

func (r *resolver) nameTaken(name string) bool {
	return r.names[name] || r.nameReserved(name)
}

// nameReserved reports names no local variable of the package may shadow.
func (r *resolver) nameReserved(name string) bool {
	return r.f.reserved[name] || r.f.used[name] != "" || token.IsKeyword(name) || types.Universe.Lookup(name) != nil
}

func (r *resolver) localName(base string) string {
	name := base
	for i := 2; r.nameTaken(name); i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	r.names[name] = true
	r.f.locals[name] = true
	return name
}

// valueName names the local variable holding b's value after what it is, as a
// hand-written injector would. These names are not a compatibility commitment.
func (r *resolver) valueName(b *binding) string {
	base, pkg := typeName(b.out)
	if b.field != "" {
		base = b.field
	}
	if base == "" && b.fn != nil {
		base = strings.TrimPrefix(b.fn.Name(), "New")
	}
	name := lowerFirst(base)
	if name == "" || name == "_" || !token.IsIdentifier(name) && !token.IsKeyword(name) {
		return r.localName("value")
	}
	if pkg == nil || !r.nameReserved(name) && !r.f.imported[name] {
		return r.localName(name)
	}
	return r.localName(fmt.Sprintf("%s%s", lowerFirst(pkg.Name()), upperFirst(base)))
}

// typeName returns the name describing t and its package, or "" when only a
// predeclared or composite type is left to describe it.
func typeName(t types.Type) (string, *types.Package) {
	switch u := t.(type) {
	case *types.Pointer:
		return typeName(u.Elem())
	case *types.Slice:
		name, pkg := typeName(u.Elem())
		if name == "" || strings.HasSuffix(name, "s") {
			return name, pkg
		}
		return fmt.Sprintf("%ss", name), pkg
	case *types.Alias:
		return u.Obj().Name(), u.Obj().Pkg()
	case *types.Named:
		return u.Obj().Name(), u.Obj().Pkg()
	}
	return "", nil
}

// lowerFirst lowers the leading word: Config, HTTPServer and PG become config,
// httpServer and pg.
func lowerFirst(s string) string {
	runes := []rune(s)
	for i, c := range runes {
		if !unicode.IsUpper(c) || i > 0 && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
			break
		}
		runes[i] = unicode.ToLower(c)
	}
	return string(runes)
}

func upperFirst(s string) string {
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
