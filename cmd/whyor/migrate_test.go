package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateWritesOnlyWhenAsked(t *testing.T) {
	const src = "package app\n\nimport \"github.com/google/wire\"\n\nvar Set = wire.NewSet()\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "sets.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args       []string
		diagnostic string
		migrated   bool
	}{
		{[]string{"migrate", dir}, "dry run", false},
		{[]string{"migrate", "-w", dir}, "next steps", true},
		{[]string{"migrate", dir}, "no Wire declaration", true},
	} {
		var out, diagnostic bytes.Buffer
		if err := runWithWriters(tc.args, &out, &diagnostic); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(diagnostic.String(), tc.diagnostic) {
			t.Fatalf("%v: %s", tc.args, diagnostic.String())
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got), "whyor.Set()") != tc.migrated {
			t.Fatalf("%v: unexpected content\n%s", tc.args, got)
		}
	}
	if err := run([]string{"migrate", dir, "extra"}); err == nil {
		t.Fatal("extra directory must be rejected")
	}
}
