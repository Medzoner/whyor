// Package atomicfile replaces files without exposing partial content.
package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Write uses a same-directory temporary file and rename, never truncating an
// existing file. It is not a transaction across several files.
func Write(path string, data []byte, perm fs.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".whyor-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary output for %s: %w", path, err)
	}
	closed := false
	defer func() {
		if !closed {
			if closeErr := f.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close temporary output %s: %w", f.Name(), closeErr))
			}
		}
		// Successful rename removes the temporary path; that absence is expected.
		if removeErr := os.Remove(f.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temporary output %s: %w", f.Name(), removeErr))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write temporary output %s: %w", f.Name(), err)
	}
	if err := f.Chmod(perm); err != nil {
		return fmt.Errorf("set temporary output permissions %s: %w", f.Name(), err)
	}
	closeErr := f.Close()
	closed = true
	if closeErr != nil {
		return fmt.Errorf("close temporary output %s: %w", f.Name(), closeErr)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("replace file %s: %w", path, err)
	}
	return nil
}
