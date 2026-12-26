package main

import (
	"fmt"
	"io"

	"github.com/Medzoner/whyor/internal/migrate"
)

const migrateNext = `whyor: next steps:
  go get github.com/Medzoner/whyor@latest
  whyor gen ./...
  go mod tidy
  go test ./...`

// runMigrate plans the migration from Wire and applies it only with -w.
func runMigrate(rest []string, out, diagnostic io.Writer) error {
	write := len(rest) > 0 && rest[0] == "-w"
	if write {
		rest = rest[1:]
	}
	dir := "."
	if len(rest) > 0 {
		dir = rest[0]
	}
	plan, err := migrate.Scan(dir)
	if err != nil {
		return fmt.Errorf("migrate from Wire (nothing was written):\n%w", err)
	}
	lines := make([]string, len(plan.Changes))
	for i, c := range plan.Changes {
		lines[i] = fmt.Sprintf("%s %s", c.Action, c.Path)
	}
	if err := writeLines(out, lines); err != nil {
		return err
	}
	if err := writeLines(diagnostic, plan.Notes); err != nil {
		return err
	}
	if len(plan.Changes) == 0 {
		return writeLines(diagnostic, []string{"whyor: no Wire declaration found"})
	}
	if !write {
		return writeLines(diagnostic, []string{"whyor: dry run; use whyor migrate -w to apply"})
	}
	if err := plan.Apply(); err != nil {
		return fmt.Errorf("apply migration: %w", err)
	}
	return writeLines(diagnostic, []string{migrateNext})
}
