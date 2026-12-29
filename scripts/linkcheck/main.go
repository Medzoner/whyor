// Command linkcheck checks that relative links in Markdown files exist.
//
// It skips fenced code blocks, inline code, and external URLs. It needs no
// network access. A broken link prints the file, the line, and the destination
// and makes the command exit non-zero.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	inlineLinkRe = regexp.MustCompile(`!?\[[^\]]*\]\(\s*(<[^>]*>|[^)\s]*)`)
	refLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\[([^\]]*)\]`)
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	if err := check(root); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func check(root string) error {
	broken := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walk %s: %w", path, err)
		}
		if d.IsDir() {
			if path != root && isSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		n, err := checkFile(path)
		if err != nil {
			return err
		}
		broken += n
		return nil
	})
	if err != nil {
		return fmt.Errorf("linkcheck %s: %w", root, err)
	}
	if broken > 0 {
		return fmt.Errorf("%d broken relative link(s)", broken)
	}
	return nil
}

func isSkippedDir(name string) bool {
	switch name {
	case ".git", "node_modules", "vendor":
		return true
	}
	return false
}

func checkFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", path, err)
	}
	lines := strings.Split(string(data), "\n")
	defs := collectDefs(lines)
	return checkLines(path, lines, defs)
}

func collectDefs(lines []string) map[string]string {
	defs := make(map[string]string)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		colon := strings.Index(line, "]:")
		if colon < 0 {
			continue
		}
		label := strings.ToLower(strings.TrimSpace(line[1:colon]))
		dest := parseDest(strings.TrimSpace(line[colon+2:]))
		if label != "" && dest != "" {
			defs[label] = dest
		}
	}
	return defs
}

func checkLines(path string, lines []string, defs map[string]string) (int, error) {
	broken := 0
	inFence := false
	fenceChar := rune(0)
	fenceLen := 0

	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if isFence(line, &inFence, &fenceChar, &fenceLen) {
			continue
		}
		if inFence {
			continue
		}
		n, err := checkLine(path, i+1, line, defs)
		if err != nil {
			return broken, err
		}
		broken += n
	}
	return broken, nil
}

func isFence(line string, inFence *bool, fenceChar *rune, fenceLen *int) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(trimmed) < 3 {
		return false
	}
	char := rune(trimmed[0])
	if char != '`' && char != '~' {
		return false
	}
	n := 0
	for n < len(trimmed) && rune(trimmed[n]) == char {
		n++
	}
	if n < 3 {
		return false
	}
	if !*inFence {
		*inFence = true
		*fenceChar = char
		*fenceLen = n
		return true
	}
	if char == *fenceChar && n >= *fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
		*inFence = false
		*fenceChar = 0
		*fenceLen = 0
		return true
	}
	return false
}

func checkLine(path string, lineNo int, line string, defs map[string]string) (int, error) {
	clean := stripInlineCode(line)
	broken := 0

	for _, m := range inlineLinkRe.FindAllStringSubmatchIndex(clean, -1) {
		dest := parseDest(clean[m[2]:m[3]])
		if dest == "" || isExternal(dest) {
			continue
		}
		ok, err := exists(filepath.Dir(path), dest)
		if err != nil {
			return broken, err
		}
		if !ok {
			_, _ = fmt.Printf("%s:%d: broken relative link: %s\n", path, lineNo, dest)
			broken++
		}
	}

	for _, m := range refLinkRe.FindAllStringSubmatchIndex(clean, -1) {
		label := strings.ToLower(strings.TrimSpace(clean[m[4]:m[5]]))
		if label == "" {
			label = strings.ToLower(strings.TrimSpace(clean[m[2]:m[3]]))
		}
		dest, ok := defs[label]
		if !ok || dest == "" || isExternal(dest) {
			continue
		}
		ok, err := exists(filepath.Dir(path), dest)
		if err != nil {
			return broken, err
		}
		if !ok {
			_, _ = fmt.Printf("%s:%d: broken relative link: %s\n", path, lineNo, dest)
			broken++
		}
	}

	return broken, nil
}

func exists(base, dest string) (bool, error) {
	clean := strings.TrimPrefix(dest, "./")
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" {
		return true, nil
	}
	_, err := os.Stat(filepath.Join(base, filepath.FromSlash(clean)))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", dest, err)
	}
	return true, nil
}

func stripInlineCode(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			_ = b.WriteByte(line[i])
			i++
			continue
		}
		start := i
		for i < len(line) && line[i] == '`' {
			i++
		}
		run := i - start
		j := i
		for j < len(line) {
			if line[j] != '`' {
				j++
				continue
			}
			k := j
			for k < len(line) && line[k] == '`' {
				k++
			}
			if k-j == run {
				j = k
				break
			}
		}
		for ; start < j; start++ {
			_ = b.WriteByte(' ')
		}
		i = j
	}
	return b.String()
}

func parseDest(raw string) string {
	dest := strings.TrimSpace(raw)
	dest = strings.TrimPrefix(dest, "<")
	dest = strings.TrimSuffix(dest, ">")
	if i := strings.IndexAny(dest, " \t"); i >= 0 {
		dest = dest[:i]
	}
	if i := strings.IndexAny(dest, "#?"); i >= 0 {
		dest = dest[:i]
	}
	return dest
}

func isExternal(dest string) bool {
	lower := strings.ToLower(dest)
	switch {
	case strings.HasPrefix(lower, "http:"), strings.HasPrefix(lower, "https:"),
		strings.HasPrefix(lower, "ftp:"), strings.HasPrefix(lower, "mailto:"),
		strings.HasPrefix(lower, "tel:"), strings.HasPrefix(lower, "javascript:"),
		strings.HasPrefix(lower, "//"), strings.HasPrefix(dest, "#"), strings.HasPrefix(dest, "/"):
		return true
	}
	return false
}
