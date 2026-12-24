package rewind

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func searchFixture(t *testing.T) *Store {
	t.Helper()
	s, _ := openTemp(t, Config{MaxAge: -1})
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	entries := []Entry{
		{Time: base, PaneID: "p1", Command: "grep Error log", Output: "first line\nError: disk full\nerror again", CWD: "/var/log"},
		{Time: base.Add(time.Hour), PaneID: "p2", Command: "ls", Output: "nothing here", Screen: "Error on screen"},
		{Time: base.Add(2 * time.Hour), PaneID: "p1", Command: "echo done", Output: "ERROR ERROR ERROR", Bookmarked: true},
	}
	if _, err := s.AddMany(entries); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSearchSubstringCaseInsensitive(t *testing.T) {
	s := searchFixture(t)
	results, err := s.Search(Query{Text: "error"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
	// Newest first.
	if results[0].Entry.Command != "echo done" || results[2].Entry.Command != "grep Error log" {
		t.Fatalf("order wrong: %q ... %q", results[0].Entry.Command, results[2].Entry.Command)
	}
	if results[0].Matches != 3 {
		t.Fatalf("Matches = %d, want 3", results[0].Matches)
	}
	// Snippet offsets delimit the match.
	for _, r := range results {
		for _, sn := range r.Snippets {
			if got := sn.Text[sn.Start:sn.End]; !strings.EqualFold(got, "error") {
				t.Fatalf("snippet %q[%d:%d] = %q", sn.Text, sn.Start, sn.End, got)
			}
		}
	}
	// Line numbers and field attribution on the oldest entry.
	oldest := results[2]
	var sawOutputLine2, sawCommand bool
	for _, sn := range oldest.Snippets {
		if sn.Field == FieldOutput && sn.Line == 2 {
			sawOutputLine2 = true
		}
		if sn.Field == FieldCommand {
			sawCommand = true
		}
	}
	if !sawOutputLine2 || !sawCommand {
		t.Fatalf("snippets = %+v", oldest.Snippets)
	}
}

func TestSearchCaseSensitiveAndFields(t *testing.T) {
	s := searchFixture(t)
	results, err := s.Search(Query{Text: "Error", CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	// "grep Error log" command + output line, and the screen entry.
	if len(results) != 2 {
		t.Fatalf("case-sensitive results = %d", len(results))
	}
	results, err = s.Search(Query{Text: "error", Fields: []Field{FieldScreen}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Snippets[0].Field != FieldScreen {
		t.Fatalf("screen-only results = %+v", results)
	}
	results, err = s.Search(Query{Text: "/var", Fields: []Field{FieldCWD}})
	if err != nil || len(results) != 1 {
		t.Fatalf("cwd search = %d, %v", len(results), err)
	}
}

func TestSearchRegexAndErrors(t *testing.T) {
	s := searchFixture(t)
	results, err := s.Search(Query{Text: `^error:`, Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Matches != 1 {
		t.Fatalf("regex results = %+v", results)
	}
	if _, err := s.Search(Query{Text: `([`, Regex: true}); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if _, err := s.Search(Query{Text: ""}); !errors.Is(err, ErrEmptyQuery) {
		t.Fatalf("empty query err = %v", err)
	}
	// Zero-width regex matches must terminate and produce snippets.
	results, err = s.Search(Query{Text: `x*`, Regex: true, Fields: []Field{FieldCommand}, MaxResults: 1})
	if err != nil || len(results) != 1 {
		t.Fatalf("zero-width regex = %+v, %v", results, err)
	}
}

func TestSearchFiltersAndCaps(t *testing.T) {
	s := searchFixture(t)
	results, err := s.Search(Query{Text: "error", PaneID: "p1"})
	if err != nil || len(results) != 2 {
		t.Fatalf("pane filter = %d, %v", len(results), err)
	}
	results, err = s.Search(Query{Text: "error", BookmarkedOnly: true})
	if err != nil || len(results) != 1 {
		t.Fatalf("bookmark filter = %d, %v", len(results), err)
	}
	since := time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC)
	results, err = s.Search(Query{Text: "error", Since: since})
	if err != nil || len(results) != 2 {
		t.Fatalf("since filter = %d, %v", len(results), err)
	}
	results, err = s.Search(Query{Text: "error", MaxResults: 1, MaxSnippetsPerEntry: 1})
	if err != nil || len(results) != 1 {
		t.Fatalf("caps = %d, %v", len(results), err)
	}
	if len(results[0].Snippets) != 1 || results[0].Matches != 3 {
		t.Fatalf("snippet cap broke match count: %+v", results[0])
	}
}

func TestSearchSnippetContextWindow(t *testing.T) {
	line := strings.Repeat("a", 200) + "NEEDLE" + strings.Repeat("b", 200)
	results, err := SearchEntries(
		[]Entry{{ID: "x", Time: time.Now(), Output: line}},
		Query{Text: "needle", ContextRunes: 10})
	if err != nil || len(results) != 1 || len(results[0].Snippets) != 1 {
		t.Fatalf("results = %+v, %v", results, err)
	}
	sn := results[0].Snippets[0]
	if sn.Text[sn.Start:sn.End] != "NEEDLE" {
		t.Fatalf("offset wrong: %q", sn.Text)
	}
	if !strings.HasPrefix(sn.Text, "…") || !strings.HasSuffix(sn.Text, "…") {
		t.Fatalf("missing ellipsis markers: %q", sn.Text)
	}
	if len([]rune(sn.Text)) != 10+6+10+2 {
		t.Fatalf("snippet rune len = %d", len([]rune(sn.Text)))
	}
}

func TestSearchUnicodeFold(t *testing.T) {
	entries := []Entry{{ID: "x", Time: time.Now(), Output: "Straße und ΣΊΣΥΦΟΣ"}}
	results, err := SearchEntries(entries, Query{Text: "σίσυφοσ"})
	if err != nil || len(results) != 1 {
		t.Fatalf("unicode fold = %+v, %v", results, err)
	}
	sn := results[0].Snippets[0]
	if got := sn.Text[sn.Start:sn.End]; !strings.EqualFold(got, "σίσυφοσ") {
		t.Fatalf("matched %q", got)
	}
}

func TestSearch100kLines(t *testing.T) {
	var entries []Entry
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	for e := 0; e < 100; e++ {
		var b strings.Builder
		for i := 0; i < 1000; i++ {
			fmt.Fprintf(&b, "entry %d line %d some ordinary output text\n", e, i)
		}
		entries = append(entries, Entry{
			ID: fmt.Sprint(e), Time: base.Add(time.Duration(e) * time.Minute),
			Output: b.String(),
		})
	}
	entries[42].Output += "the needle is here\n"
	results, err := SearchEntries(entries, Query{Text: "needle"})
	if err != nil || len(results) != 1 {
		t.Fatalf("100k-line search = %d results, %v", len(results), err)
	}
	sn := results[0].Snippets[0]
	if sn.Line != 1001 || sn.Text[sn.Start:sn.End] != "needle" {
		t.Fatalf("snippet = %+v", sn)
	}
}

func BenchmarkSearch100kLines(b *testing.B) {
	var entries []Entry
	for e := 0; e < 100; e++ {
		entries = append(entries, Entry{
			ID:     fmt.Sprint(e),
			Output: strings.Repeat("some ordinary output text with words\n", 1000),
		})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		results, err := SearchEntries(entries, Query{Text: "ordinary"})
		if err != nil || len(results) != 100 {
			b.Fatalf("results = %d, %v", len(results), err)
		}
	}
}
