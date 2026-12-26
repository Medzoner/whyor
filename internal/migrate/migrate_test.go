package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func module(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.com/app\n\ngo 1.26\n"
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const wireSource = `//go:build wireinject
// +build wireinject

package app

import (
	"errors"
	"io"
	stdtime "time"

	"github.com/google/wire"
)

// Providers wires the store.
var Providers = wire.NewSet(
	NewConfig, // keep this comment
	wire.Bind(new(Store), new(*PG)),
	wire.Struct(new(Deps), "*"),
	wire.Struct(new(Other), "A", "B"),
	wire.FieldsOf(new(*Config), "Addr"),
	wire.Value(42),
	wire.InterfaceValue(new(io.Reader), reader),
)

// timeout is a helper Wire used to copy.
func timeout() stdtime.Duration { return stdtime.Second }

func InitApp(name string) (*App, func(), error) {
	wire.Build(Providers, wire.NewSet(timeout), NewApp)
	return nil, nil, errors.New("unreachable")
}

func InitOther() Other {
	panic(wire.Build(Providers))
}
`

const wantMain = `//go:build whyor
// +build whyor

package app

import (
	"io"

	"github.com/Medzoner/whyor"
)

// Providers wires the store.
var Providers = whyor.Set(
	NewConfig, // keep this comment
	whyor.Bind[Store, *PG](),
	whyor.Struct[Deps]("*"),
	whyor.Struct[Other]("A", "B"),
	whyor.FieldsOf[*Config]("Addr"),
	whyor.Value(42),
	whyor.Value[io.Reader](reader),
)

func InitApp(name string) (*App, func(), error) {
	panic(whyor.Build(Providers, whyor.Set(timeout), NewApp))
}

func InitOther() Other {
	panic(whyor.Build(Providers))
}
`

const wantHelpers = `package app

import (
	stdtime "time"
)

// timeout is a helper Wire used to copy.
func timeout() stdtime.Duration { return stdtime.Second }
`

func TestMigrate(t *testing.T) {
	dir := module(t, map[string]string{
		"wire.go":              wireSource,
		"wire_gen.go":          wireHeader + "\n\npackage app\n",
		"app.go":               "package app\n\ntype Deps struct {\n\tA int `json:\"a\" wire:\"-\"`\n}\n",
		"untouched.go":         "package app\n\n// wire is only a word here.\nvar   x = 1\n",
		"sets/sets.go":         "package sets\n\nimport w \"github.com/goforj/wire\"\n\nvar Set w.ProviderSet = w.NewSet()\n",
		"testdata/wire.go":     wireSource,
		"nested/go.mod":        "module example.com/nested\n",
		"nested/wire.go":       wireSource,
		"node/.hidden/wire.go": wireSource,
	})
	plan, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 5 || len(plan.Notes) != 1 {
		t.Fatalf("changes=%v notes=%v", plan.Changes, plan.Notes)
	}
	if got := read(t, filepath.Join(dir, "wire.go")); got != wireSource {
		t.Fatal("Scan must not write")
	}
	if err := plan.Apply(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"wire.go":         wantMain,
		"wire_helpers.go": wantHelpers,
		"app.go":          "package app\n\ntype Deps struct {\n\tA int `json:\"a\" whyor:\"-\"`\n}\n",
		"untouched.go":    "package app\n\n// wire is only a word here.\nvar   x = 1\n",
		"sets/sets.go":    "package sets\n\nimport w \"github.com/Medzoner/whyor\"\n\nvar Set w.Option = w.Set()\n",
		"nested/wire.go":  wireSource,
	} {
		if got := read(t, filepath.Join(dir, name)); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "wire_gen.go")); !os.IsNotExist(err) {
		t.Errorf("wire_gen.go must be removed: %v", err)
	}
	again, err := Scan(dir)
	if err != nil || len(again.Changes) != 0 {
		t.Fatalf("migration must be idempotent: %v %v", again.Changes, err)
	}
}

func TestUnsupportedConstructsAreAllReported(t *testing.T) {
	const header = "//go:build wireinject\n\npackage app\n\nimport \"github.com/google/wire\"\n\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"several": {
			files: map[string]string{
				"a.go": header + "var A = wire.NewSet(wire.Struct(new(T)))\n",
				"b.go": header + "var B = wire.Bind((*I)(nil), new(T))\n\nvar C wire.Binding\n",
			},
			want: []string{"a.go:7:", "at least 2 arguments", "b.go:7:", "expected new(T)", "unsupported use of wire.Binding"},
		},
		"stray build":  {map[string]string{"a.go": header + "var _ = wire.Build()\n"}, []string{"first statement of an injector"}},
		"dot import":   {map[string]string{"a.go": "package app\n\nimport . \"github.com/google/wire\"\n"}, []string{"dot import"}},
		"name clash":   {map[string]string{"a.go": header + "var whyor = wire.NewSet()\n"}, []string{"conflicts with the new import"}},
		"other tags":   {map[string]string{"a.go": strings.Replace(header, "wireinject", "wireinject && linux", 1) + "func helper() {}\n"}, []string{"other tags"}},
		"file exists":  {map[string]string{"a.go": header + "func helper() {}\n", "a_helpers.go": "package app\n"}, []string{"already exists"}},
		"syntax error": {map[string]string{"a.go": header + "func {\n"}, []string{"parse"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := module(t, tc.files)
			plan, err := Scan(dir)
			if err == nil || len(plan.Changes) != 0 {
				t.Fatalf("want an error and no plan, got %v", plan.Changes)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in: %v", want, err)
				}
			}
		})
	}
}
