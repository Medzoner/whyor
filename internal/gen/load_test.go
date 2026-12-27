package gen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fixture writes files into a temporary package tree of this module and
// returns its package pattern and directory.
func fixture(t *testing.T, files map[string]string) (pattern, dir string) {
	t.Helper()
	dir, err := os.MkdirTemp("testdata", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove fixture: %v", err)
		}
	})
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return "./internal/gen/testdata/" + filepath.Base(dir), dir
}

func goTest(t *testing.T, pattern string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", pattern)
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated package fails: %v\n%s", err, out)
	}
}

// Run hides a failing fast load behind the source load, so test it directly.
func TestFastLoadGeneratesExamples(t *testing.T) {
	outputs, err := plan(loadFast, "../..", []string{"./examples/..."}, false)
	if err != nil || len(outputs) != 0 {
		t.Fatalf("stale outputs=%v err=%v", outputs, err)
	}
}

func TestFastLoadFollowsSetsAcrossPackages(t *testing.T) {
	const prefix = "github.com/Medzoner/whyor/internal/gen/testdata/"
	root, dir := fixture(t, map[string]string{
		"c/c.go": "package c\n\nimport \"github.com/Medzoner/whyor\"\n\ntype C struct{}\n\nfunc New() *C { return &C{} }\n\nvar Set = whyor.Set(New)\n",
	})
	base := prefix + filepath.Base(dir)
	for name, src := range map[string]string{
		"b/b.go":  "package b\n\nimport (\n\t\"github.com/Medzoner/whyor\"\n\t\"" + base + "/c\"\n)\n\ntype B struct{ C *c.C }\n\nfunc New(c *c.C) *B { return &B{c} }\n\nvar Set = whyor.Set(New, c.Set)\n",
		"a.go":    "package a\n",
		"wire.go": "//go:build whyor\n\npackage a\n\nimport (\n\t\"github.com/Medzoner/whyor\"\n\t\"" + base + "/b\"\n)\n\nfunc Init() *b.B { panic(whyor.Build(b.Set)) }\n",
	} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fast, err := plan(loadFast, "../..", []string{root}, false)
	if err != nil {
		t.Fatal(err)
	}
	full, err := plan(load, "../..", []string{root}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(fast) != 1 || len(full) != 1 || string(fast[0].source) != string(full[0].source) {
		t.Fatalf("fast and source loads differ:\n%v\n%v", fast, full)
	}
	if !strings.Contains(string(fast[0].source), "c.New()") {
		t.Fatalf("missing provider of the nested set:\n%s", fast[0].source)
	}
}

func TestVariadicProviderAndInjector(t *testing.T) {
	pattern, _ := fixture(t, map[string]string{
		"app.go": `package x

type Option string

type App struct{ Options []Option }

func NewApp(n int, options ...Option) *App { return &App{options[:n]} }
`,
		"wire.go": `//go:build whyor

package x

import "github.com/Medzoner/whyor"

func Init(n int, options ...Option) *App { panic(whyor.Build(NewApp)) }
`,
		"app_test.go": `package x

import "testing"

func TestInit(t *testing.T) {
	if app := Init(2, "a", "b", "c"); len(app.Options) != 2 || app.Options[1] != "b" {
		t.Fatal(app)
	}
}
`,
	})
	if _, err := Run("../..", []string{pattern}, true); err != nil {
		t.Fatal(err)
	}
	goTest(t, pattern)
}

// Names that would shadow a package, a predeclared identifier or a keyword
// must be avoided, including for packages imported by a later injector.
func TestLocalNamesDoNotShadow(t *testing.T) {
	pattern, dir := fixture(t, map[string]string{
		"app.go": `package x

import (
	"net/url"
	"time"
)

type (
	URL    struct{}
	Time   struct{}
	Type   struct{}
	String struct{}
	Error  struct{}
	App    struct {
		At  time.Time
		Raw *url.URL
	}
)

func NewURL() *URL       { return &URL{} }
func NewTime() *Time     { return &Time{} }
func NewType() *Type     { return &Type{} }
func NewString() *String { return &String{} }
func NewError() (*Error, error) { return &Error{}, nil }

func NewApp(*URL, *Time, *Type, *String, *Error, time.Time, *url.URL) *App { return &App{} }
func NewRaw() *url.URL                                                { return &url.URL{} }
`,
		"wire.go": `//go:build whyor

package x

import (
	"time"

	"github.com/Medzoner/whyor"
)

func InitTime() *Time { panic(whyor.Build(NewTime)) }

func Init() (*App, error) {
	panic(whyor.Build(NewApp, NewURL, NewTime, NewType, NewString, NewError, NewRaw,
		whyor.Value(time.Unix(0, 0))))
}
`,
		"app_test.go": "package x\n\nimport \"testing\"\n\nfunc TestInit(t *testing.T) {\n\tif _, err := Init(); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n",
	})
	if _, err := Run("../..", []string{pattern}, true); err != nil {
		t.Fatal(err)
	}
	goTest(t, pattern)
	src, err := os.ReadFile(filepath.Join(dir, genFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), " v1 ") {
		t.Fatalf("local names must describe their value:\n%s", src)
	}
}

func TestLowerFirst(t *testing.T) {
	for in, want := range map[string]string{
		"Config": "config", "HTTPServer": "httpServer", "PG": "pg", "SMSCfg": "smsCfg", "already": "already", "": "",
	} {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAwkwardNamesCompile(t *testing.T) {
	pattern, _ := fixture(t, map[string]string{
		"app.go": "package x\n\nfunc NewJSON() int { return 1 }\n\nfunc New_() string { return \"\" }\n",
		"wire.go": `//go:build whyor

package x

import (
	j "encoding/json"

	"github.com/Medzoner/whyor"
)

func InitJSON() int { panic(whyor.Build(NewJSON)) }

func InitBlank() string { panic(whyor.Build(New_)) }

func Init() func() ([]byte, error) {
	panic(whyor.Build(whyor.Value(func() ([]byte, error) { json2 := 0; return j.Marshal(json2) })))
}
`,
		"app_test.go": "package x\n\nimport \"testing\"\n\nfunc TestInit(t *testing.T) {\n\tif b, err := Init()(); err != nil || string(b) != \"0\" {\n\t\tt.Fatal(b, err)\n\t}\n}\n",
	})
	if _, err := Run("../..", []string{pattern}, true); err != nil {
		t.Fatal(err)
	}
	goTest(t, pattern)
}
