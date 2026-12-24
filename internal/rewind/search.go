package rewind

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Field identifies a searchable text field of an Entry.
type Field int

const (
	FieldCommand Field = iota
	FieldOutput
	FieldScreen
	FieldCWD
)

func (f Field) String() string {
	switch f {
	case FieldCommand:
		return "command"
	case FieldOutput:
		return "output"
	case FieldScreen:
		return "screen"
	case FieldCWD:
		return "cwd"
	}
	return "unknown"
}

func (e Entry) fieldText(f Field) string {
	switch f {
	case FieldCommand:
		return e.Command
	case FieldOutput:
		return e.Output
	case FieldScreen:
		return e.Screen
	case FieldCWD:
		return e.CWD
	}
	return ""
}

// Query describes a global search across entries. Matching is
// line-oriented: a match never spans a newline, and regex ^ and $
// anchor at line boundaries.
type Query struct {
	Text          string
	Regex         bool // Text is a regular expression (RE2 syntax)
	CaseSensitive bool // default is case-insensitive

	// Fields limits which fields are searched, in snippet order.
	// Empty means command, output, screen, then cwd.
	Fields []Field

	// Optional filters; zero values match everything.
	PaneID         string
	SessionID      string
	BookmarkedOnly bool
	Since          time.Time // inclusive
	Until          time.Time // inclusive

	// MaxResults caps returned entries; <= 0 means no cap.
	MaxResults int
	// MaxSnippetsPerEntry caps snippets kept per entry (Matches still
	// counts every match). 0 means the default of 10; negative means
	// no cap.
	MaxSnippetsPerEntry int
	// ContextRunes is how many runes of context a snippet keeps on each
	// side of the match. 0 means the default of 40; negative means none.
	ContextRunes int
}

// Snippet is one match in context. Start and End are byte offsets into
// Text delimiting the matched part, so Text[Start:End] is the match.
type Snippet struct {
	Field Field
	Line  int // 1-based line number within the field
	Text  string
	Start int
	End   int
}

// Result is one matching entry with its snippets and total match count
// across the searched fields.
type Result struct {
	Entry    Entry
	Snippets []Snippet
	Matches  int
}

// Search runs q over the whole store and returns matching entries
// newest first. An invalid regex or empty text is an error, never a
// silent empty result.
func (s *Store) Search(q Query) ([]Result, error) {
	s.mu.RLock()
	entries := append([]Entry(nil), s.entries...)
	s.mu.RUnlock()
	return SearchEntries(entries, q)
}

// SearchEntries runs q over entries, which must be chronological
// (oldest first, as List returns); results come back newest first.
// It scans line by line with a single compiled matcher, which handles
// on the order of 100k lines in a few milliseconds for substring
// queries; there is no index to keep in sync.
func SearchEntries(entries []Entry, q Query) ([]Result, error) {
	if q.Text == "" {
		return nil, ErrEmptyQuery
	}
	match, err := compileMatcher(q)
	if err != nil {
		return nil, err
	}
	fields := q.Fields
	if len(fields) == 0 {
		fields = []Field{FieldCommand, FieldOutput, FieldScreen, FieldCWD}
	}
	maxSnippets := q.MaxSnippetsPerEntry
	if maxSnippets == 0 {
		maxSnippets = 10
	}
	context := q.ContextRunes
	if context == 0 {
		context = 40
	}
	if context < 0 {
		context = 0
	}

	var results []Result
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if !q.matchesFilters(e) {
			continue
		}
		var res Result
		res.Entry = e
		for _, f := range fields {
			text := e.fieldText(f)
			if text == "" {
				continue
			}
			lineNo := 0
			for len(text) > 0 {
				var line string
				if j := strings.IndexByte(text, '\n'); j >= 0 {
					line, text = text[:j], text[j+1:]
				} else {
					line, text = text, ""
				}
				lineNo++
				line = strings.TrimSuffix(line, "\r")
				for _, span := range match(line) {
					res.Matches++
					if maxSnippets < 0 || len(res.Snippets) < maxSnippets {
						res.Snippets = append(res.Snippets,
							makeSnippet(f, lineNo, line, span[0], span[1], context))
					}
				}
			}
		}
		if res.Matches == 0 {
			continue
		}
		results = append(results, res)
		if q.MaxResults > 0 && len(results) >= q.MaxResults {
			break
		}
	}
	return results, nil
}

func (q Query) matchesFilters(e Entry) bool {
	if q.PaneID != "" && e.PaneID != q.PaneID {
		return false
	}
	if q.SessionID != "" && e.SessionID != q.SessionID {
		return false
	}
	if q.BookmarkedOnly && !e.Bookmarked {
		return false
	}
	if !q.Since.IsZero() && e.Time.Before(q.Since) {
		return false
	}
	if !q.Until.IsZero() && e.Time.After(q.Until) {
		return false
	}
	return true
}

// matcher returns the non-overlapping match spans in one line.
type matcher func(line string) [][2]int

func compileMatcher(q Query) (matcher, error) {
	if q.Regex {
		pattern := q.Text
		if !q.CaseSensitive {
			pattern = "(?i)" + pattern
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("rewind: invalid regex %q: %w", q.Text, err)
		}
		return func(line string) [][2]int {
			idx := re.FindAllStringIndex(line, -1)
			spans := make([][2]int, len(idx))
			for i, p := range idx {
				spans[i] = [2]int{p[0], p[1]}
			}
			return spans
		}, nil
	}
	needle := q.Text
	if q.CaseSensitive {
		return func(line string) [][2]int { return substringSpans(line, needle) }, nil
	}
	if isASCII(needle) {
		lowerNeedle := strings.ToLower(needle)
		return func(line string) [][2]int {
			if isASCII(line) {
				// ASCII lowercasing preserves byte offsets.
				return substringSpans(strings.ToLower(line), lowerNeedle)
			}
			return foldSpans(line, needle)
		}, nil
	}
	return func(line string) [][2]int { return foldSpans(line, needle) }, nil
}

func substringSpans(line, needle string) [][2]int {
	var spans [][2]int
	for off := 0; off+len(needle) <= len(line); {
		j := strings.Index(line[off:], needle)
		if j < 0 {
			break
		}
		start := off + j
		spans = append(spans, [2]int{start, start + len(needle)})
		off = start + len(needle)
	}
	return spans
}

// foldSpans is the Unicode-aware case-insensitive path: simple case
// folding per rune, with byte offsets tracked explicitly so folding
// that changes encoded length cannot corrupt snippet offsets.
func foldSpans(line, needle string) [][2]int {
	needleRunes := []rune(needle)
	var spans [][2]int
	for off := 0; off < len(line); {
		end, ok := foldMatchAt(line, off, needleRunes)
		if ok {
			spans = append(spans, [2]int{off, end})
			off = end
			continue
		}
		_, size := utf8.DecodeRuneInString(line[off:])
		off += size
	}
	return spans
}

func foldMatchAt(line string, off int, needle []rune) (int, bool) {
	pos := off
	for _, want := range needle {
		if pos >= len(line) {
			return 0, false
		}
		got, size := utf8.DecodeRuneInString(line[pos:])
		if !strings.EqualFold(string(got), string(want)) {
			return 0, false
		}
		pos += size
	}
	return pos, true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// makeSnippet windows a line around a match, keeping context runes on
// each side and marking truncation with an ellipsis. Offsets are
// recomputed against the windowed text.
func makeSnippet(f Field, lineNo int, line string, start, end, context int) Snippet {
	runes := []rune(line)
	runeStart := utf8.RuneCountInString(line[:start])
	runeEnd := runeStart + utf8.RuneCountInString(line[start:end])
	lo := max(0, runeStart-context)
	hi := min(len(runes), runeEnd+context)

	var b strings.Builder
	if lo > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[lo:runeStart]))
	snippetStart := b.Len()
	b.WriteString(string(runes[runeStart:runeEnd]))
	snippetEnd := b.Len()
	b.WriteString(string(runes[runeEnd:hi]))
	if hi < len(runes) {
		b.WriteString("…")
	}
	return Snippet{
		Field: f,
		Line:  lineNo,
		Text:  b.String(),
		Start: snippetStart,
		End:   snippetEnd,
	}
}
