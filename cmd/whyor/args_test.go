package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateArgs(t *testing.T) {
	for _, args := range [][]string{
		{"init"},
		{"init", "./-directory"},
		{"show"},
		{"show", "-f", "json"},
		{"show", "-f", "dot", "./..."},
		{"show", "-f", "tree", "."},
		{"show", "-f", "mermaid", "."},
		{"gen"},
		{"gen", "-w", "./..."},
		{"gen", "./a", "./b"},
		{"check", "./..."},
		{"unused", "./..."},
	} {
		if err := validateArgs(args[0], args[1:]); err != nil {
			t.Errorf("valid arguments %q rejected: %v", args, err)
		}
	}
}

func TestInvalidArgsProduceNoOutput(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"nope"},
		{"init", "a", "b"},
		{"init", "-w"},
		{"init", ""},
		{"show", "-f"},
		{"show", "-f", "yaml"},
		{"show", ".", "-f", "json"},
		{"show", "-f", "json", "-f", "dot"},
		{"show", "-f", "json", ""},
		{"show", "-f=json"},
		{"gen", "-w", "-w"},
		{"gen", ".", "-w"},
		{"gen", "-tags=custom"},
		{"check", "-w"},
		{"unused", "-f", "json"},
		{"gen", ""},
		{"check", ""},
		{"unused", ""},
	} {
		var out, diagnostic bytes.Buffer
		if err := runWithWriters(args, &out, &diagnostic); err == nil {
			t.Errorf("invalid arguments %q accepted", args)
		}
		if out.Len() != 0 || diagnostic.Len() != 0 {
			t.Errorf("invalid arguments %q produced output", args)
		}
	}
}

func TestInvalidInitDoesNotCreateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "must-not-exist")
	var out bytes.Buffer
	if err := runWithWriters([]string{"init", dir, "extra"}, &out, &out); err == nil {
		t.Fatal("expected argument error")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid invocation created directory or stat failed: %v", err)
	}
}
