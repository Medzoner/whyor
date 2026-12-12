package gen

import (
	"bytes"
	"testing"
)

// A fresh load prevents caches or previously rewritten ASTs from hiding
// nondeterminism. Reusing the loaded AST also checks generation does not mutate
// the declarations in a way that changes subsequent output.
func TestRepeatedGenerationIsIdentical(t *testing.T) {
	baseline := map[string][]byte{}
	for loadNumber := range 2 {
		pkgs, decls, err := load("../..", []string{"./examples/..."})
		if err != nil {
			t.Fatal(err)
		}
		for _, pkg := range pkgs {
			for generation := range 2 {
				src, err := generate(pkg, decls, options{})
				if err != nil {
					t.Fatal(err)
				}
				if loadNumber == 0 && generation == 0 {
					baseline[pkg.PkgPath] = bytes.Clone(src)
					continue
				}
				if !bytes.Equal(baseline[pkg.PkgPath], src) {
					t.Fatalf("%s: output differs on load %d, generation %d", pkg.PkgPath, loadNumber, generation)
				}
			}
		}
	}
}
