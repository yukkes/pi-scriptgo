package diff

import (
	"regexp"
	"strconv"
	"strings"

	"scriptgo/rt"
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// applyHunk is one hunk of a unified diff: the lines it expects and the
// lines it leaves, each with its newline unless the patch marks the line as
// the end of a file without one.
type applyHunk struct {
	oldStart int
	old, new []string
}

func parseHunks(patch string) ([]applyHunk, bool) {
	var hunks []applyHunk
	lines := strings.Split(patch, "\n")
	for i := 0; i < len(lines); i++ {
		m := hunkHeader.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		h := applyHunk{}
		h.oldStart, _ = strconv.Atoi(m[1])
		oldCount, newCount := 1, 1
		if m[2] != "" {
			oldCount, _ = strconv.Atoi(m[2])
		}
		if m[4] != "" {
			newCount, _ = strconv.Atoi(m[4])
		}
		var lastOld, lastNew bool // whether the previous line went to old/new
		for i+1 < len(lines) && (len(h.old) < oldCount || len(h.new) < newCount || strings.HasPrefix(lines[i+1], "\\")) {
			i++
			l := lines[i]
			if strings.HasPrefix(l, "\\") {
				// "\ No newline at end of file": the line before has none.
				if lastOld {
					h.old[len(h.old)-1] = strings.TrimSuffix(h.old[len(h.old)-1], "\n")
				}
				if lastNew {
					h.new[len(h.new)-1] = strings.TrimSuffix(h.new[len(h.new)-1], "\n")
				}
				continue
			}
			op, text := byte(' '), ""
			if l != "" {
				op, text = l[0], l[1:]
			}
			lastOld, lastNew = false, false
			switch op {
			case ' ':
				h.old, h.new = append(h.old, text+"\n"), append(h.new, text+"\n")
				lastOld, lastNew = true, true
			case '-':
				h.old = append(h.old, text+"\n")
				lastOld = true
			case '+':
				h.new = append(h.new, text+"\n")
				lastNew = true
			default:
				return nil, false
			}
		}
		hunks = append(hunks, h)
	}
	return hunks, true
}

// splitKeep splits s into lines that keep their "\n".
func splitKeep(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

func fits(lines []string, at int, want []string) bool {
	if at < 0 || at+len(want) > len(lines) {
		return false
	}
	for i, w := range want {
		if lines[at+i] != w {
			return false
		}
	}
	return true
}

// ApplyPatch implements `diff.applyPatch(source, patch)`: the patched text,
// or false when a hunk does not fit. Like jsdiff, a hunk that does not fit at
// its line is tried at the nearest lines after and before it.
func ApplyPatch(source string, patch rt.Value, _ ...rt.Value) rt.Value {
	text, ok := patch.(string)
	if !ok {
		text = FormatPatch(patch)
	}
	hunks, ok := parseHunks(text)
	if !ok {
		return false
	}
	lines := splitKeep(source)
	offset, minLine := 0, 0
	for _, h := range hunks {
		want := h.oldStart - 1 + offset
		if h.oldStart == 0 || len(h.old) == 0 {
			want = h.oldStart + offset
		}
		at := -1
		for d := 0; d <= len(lines); d++ {
			if want+d >= minLine && fits(lines, want+d, h.old) {
				at = want + d
				break
			}
			if d > 0 && want-d >= minLine && fits(lines, want-d, h.old) {
				at = want - d
				break
			}
		}
		if at < 0 {
			return false
		}
		rest := append(append([]string{}, h.new...), lines[at+len(h.old):]...)
		lines = append(lines[:at], rest...)
		offset += len(h.new) - len(h.old) + (at - want)
		minLine = at + len(h.new)
	}
	return strings.Join(lines, "")
}
