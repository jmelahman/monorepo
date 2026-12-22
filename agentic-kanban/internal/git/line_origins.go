package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// maxBlameRanges is how many line ranges one blame is limited to. A file with
// more changed places is blamed whole.
const maxBlameRanges = 200

// ChangedLineOrigins returns, for the lines that commit sha changed or removed,
// how many of them each earlier commit had added. It leaves out blank lines,
// lines the commit only moved or indented, and files IsDerivedPath names.
// Lines that an earlier commit only moved count for the commit that wrote them.
//
// A non-nil error means git could not answer; callers must not treat that as a
// commit that changed nothing.
func ChangedLineOrigins(ctx context.Context, repo, sha string) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-c", "core.quotePath=false", "-C", repo, "show",
		"--no-ext-diff", "--no-textconv", "--no-color", "-M", "-U0", "--src-prefix=a/", "--dst-prefix=b/",
		"--format=", "--end-of-options", sha).Output()
	if err != nil {
		return nil, fmt.Errorf("git show %s: %w", sha, err)
	}
	files, err := removedLines(out)
	if err != nil {
		return nil, fmt.Errorf("diff of %s: %w", sha, err)
	}
	counts := map[string]int{}
	for name, lines := range files {
		if IsDerivedPath(name) {
			continue
		}
		if err := countLineOrigins(ctx, repo, sha+"^", name, lines, counts); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// removedLines reads a -U0 patch and returns the line numbers each old file
// lost, in order. A removed line whose text the patch also adds has moved, and
// is left out.
func removedLines(patch []byte) (map[string][]int, error) {
	type removed struct {
		path, text string
		line       int
	}
	var gone []removed
	added := map[string]int{}
	old := ""
	r := bufio.NewReader(bytes.NewReader(patch))
	next := func() (string, error) {
		line, err := r.ReadString('\n')
		if errors.Is(err, io.EOF) && line != "" {
			err = nil
		}
		return strings.TrimSuffix(line, "\n"), err
	}
	for {
		line, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if name, ok := strings.CutPrefix(line, "--- "); ok {
			// git ends a name that has spaces with a tab.
			name = strings.TrimSuffix(name, "\t")
			if unquoted, err := strconv.Unquote(name); err == nil {
				name = unquoted
			}
			old = strings.TrimPrefix(name, "a/")
			continue
		}
		m := hunkHeader.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		minus, plus := hunkCount(m[2]), hunkCount(m[3])
		// The hunk's own lines are counted off, as their text can look like a
		// header.
		for minus+plus > 0 {
			line, err := next()
			if err != nil {
				return nil, fmt.Errorf("hunk ends early: %w", err)
			}
			switch {
			case strings.HasPrefix(line, "-"):
				if text := lineText(line[1:]); text != "" {
					gone = append(gone, removed{path: old, text: text, line: start})
				}
				start++
				minus--
			case strings.HasPrefix(line, "+"):
				added[lineText(line[1:])]++
				plus--
			}
		}
	}
	out := map[string][]int{}
	for _, l := range gone {
		if added[l.text] > 0 {
			added[l.text]--
			continue
		}
		out[l.path] = append(out[l.path], l.line)
	}
	return out, nil
}

func hunkCount(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

// lineText is a line without its white space, as indenting isn't a change.
func lineText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// countLineOrigins blames the given lines of name at rev, in ascending order,
// and adds them to counts by the commit that wrote them.
func countLineOrigins(ctx context.Context, repo, rev, name string, lines []int, counts map[string]int) error {
	args := []string{"-C", repo, "blame", "--incremental", "-w", "-M", "-C"}
	var ranges []string
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] == lines[j]+1 {
			j++
		}
		ranges = append(ranges, fmt.Sprintf("-L%d,%d", lines[i], lines[j]))
		i = j + 1
	}
	if len(ranges) <= maxBlameRanges {
		args = append(args, ranges...)
	}
	out, err := exec.CommandContext(ctx, "git", append(args, rev, "--", name)...).Output()
	if err != nil {
		return fmt.Errorf("git blame %s at %s: %w", name, rev, err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		// A run starts with "<sha> <original line> <final line> <line count>".
		// Every other line starts with a lowercase keyword and a space.
		if len(line) < 42 || line[40] != ' ' || !isHexSHA(line[:40]) {
			continue
		}
		fields := strings.Fields(line[41:])
		if len(fields) != 3 {
			continue
		}
		first, err1 := strconv.Atoi(fields[1])
		n, err2 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil {
			continue
		}
		from, _ := slices.BinarySearch(lines, first)
		to, _ := slices.BinarySearch(lines, first+n)
		if to > from {
			counts[line[:40]] += to - from
		}
	}
	return nil
}

var derivedNames = map[string]bool{
	"bun.lockb": true, "go.sum": true, "npm-shrinkwrap.json": true, "package-lock.json": true, "pnpm-lock.yaml": true,
}

// IsDerivedPath reports whether a file is a lockfile, generated output or
// documentation, by its name.
func IsDerivedPath(p string) bool {
	p = strings.ToLower(p)
	base := path.Base(p)
	if derivedNames[base] {
		return true
	}
	switch path.Ext(base) {
	case ".lock", ".md", ".mdx", ".rst", ".adoc", ".snap", ".map":
		return true
	}
	for _, part := range []string{".pb.go", "_pb2.py", ".min.js", ".min.css"} {
		if strings.HasSuffix(base, part) {
			return true
		}
	}
	// api.gen.ts, api_gen.go, api.generated.ts, zz_generated.go
	stem := strings.TrimSuffix(base, path.Ext(base))
	for _, end := range []string{".gen", "_gen", ".generated", "_generated"} {
		if strings.HasSuffix(stem, end) {
			return true
		}
	}
	for dir := range strings.SplitSeq(path.Dir(p), "/") {
		switch dir {
		case "docs", "dist", "vendor", "node_modules", "generated", "__generated__", "__snapshots__", ".board":
			return true
		}
	}
	return false
}
