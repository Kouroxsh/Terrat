package rewind

import (
	"fmt"
	"strings"
)

// DiffKind classifies one line of a Diff.
type DiffKind int

const (
	DiffContext DiffKind = iota // present in both texts
	DiffRemoved                 // only in the old text
	DiffAdded                   // only in the new text
)

// Prefix returns the two-character marker the review UI already uses:
// "  " context, "- " removed, "+ " added.
func (k DiffKind) Prefix() string {
	switch k {
	case DiffRemoved:
		return "- "
	case DiffAdded:
		return "+ "
	}
	return "  "
}

// DiffLine is one line of a line diff.
type DiffLine struct {
	Kind DiffKind
	Text string
}

func (l DiffLine) String() string { return l.Kind.Prefix() + l.Text }

// maxDiffCells bounds the LCS table. Beyond it (two large texts with a
// large differing middle) Diff falls back to removing the whole middle
// and adding the new one, which stays correct and linear instead of
// allocating an unbounded table on the UI path.
const maxDiffCells = 1_000_000

// Diff computes a line diff of oldText and newText. Common leading and
// trailing lines are trimmed first, so the usual case — two screens or
// outputs differing in a few lines — is fast even for long texts.
// Identical texts yield all-context lines; two empty texts yield none.
func Diff(oldText, newText string) []DiffLine {
	x := splitLines(oldText)
	y := splitLines(newText)
	var out []DiffLine
	emit := func(kind DiffKind, lines []string) {
		for _, s := range lines {
			out = append(out, DiffLine{kind, s})
		}
	}

	// Trim common prefix and suffix.
	p := 0
	for p < len(x) && p < len(y) && x[p] == y[p] {
		p++
	}
	emit(DiffContext, x[:p])
	x, y = x[p:], y[p:]
	k := 0
	for k < len(x) && k < len(y) && x[len(x)-1-k] == y[len(y)-1-k] {
		k++
	}
	tail := x[len(x)-k:]
	x, y = x[:len(x)-k], y[:len(y)-k]

	if len(x) > 0 && len(y) > 0 && (len(x)+1) <= maxDiffCells/(len(y)+1) {
		w := len(y) + 1
		dp := make([]int, (len(x)+1)*w)
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				at := i*w + j
				if x[i] == y[j] {
					dp[at] = dp[at+w+1] + 1
				} else {
					dp[at] = max(dp[at+1], dp[at+w])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) && j < len(y) {
			switch {
			case x[i] == y[j]:
				emit(DiffContext, x[i:i+1])
				i++
				j++
			case dp[(i+1)*w+j] >= dp[i*w+j+1]:
				emit(DiffRemoved, x[i:i+1])
				i++
			default:
				emit(DiffAdded, y[j:j+1])
				j++
			}
		}
		x, y = x[i:], y[j:]
	}
	emit(DiffRemoved, x)
	emit(DiffAdded, y)
	emit(DiffContext, tail)
	return out
}

// FormatDiff renders diff lines with their prefixes, one per line.
func FormatDiff(lines []DiffLine) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = l.String()
	}
	return strings.Join(parts, "\n")
}

// Compare diffs the primary text (Entry.Text) of two stored entries,
// old first. Unknown IDs return ErrNotFound.
func (s *Store) Compare(oldID, newID string) ([]DiffLine, error) {
	oldEntry, ok := s.Get(oldID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, oldID)
	}
	newEntry, ok := s.Get(newID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, newID)
	}
	return Diff(oldEntry.Text(), newEntry.Text()), nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}
