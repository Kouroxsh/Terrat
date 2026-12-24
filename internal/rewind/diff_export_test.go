package rewind

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDiffBasic(t *testing.T) {
	got := FormatDiff(Diff("a\nb\nc\nd", "a\nx\nc\nd\ne"))
	want := "  a\n- b\n+ x\n  c\n  d\n+ e"
	if got != want {
		t.Fatalf("diff:\n%s\nwant:\n%s", got, want)
	}
}

func TestDiffIdenticalAndEmpty(t *testing.T) {
	lines := Diff("same\ntext", "same\ntext")
	for _, l := range lines {
		if l.Kind != DiffContext {
			t.Fatalf("identical diff has non-context line: %+v", lines)
		}
	}
	if lines := Diff("", ""); len(lines) != 0 {
		t.Fatalf("empty diff = %+v", lines)
	}
	if got := FormatDiff(Diff("", "new")); got != "+ new" {
		t.Fatalf("empty->text diff = %q", got)
	}
	if got := FormatDiff(Diff("old", "")); got != "- old" {
		t.Fatalf("text->empty diff = %q", got)
	}
	// CRLF input is normalized.
	if got := FormatDiff(Diff("a\r\nb", "a\nb")); got != "  a\n  b" {
		t.Fatalf("CRLF diff = %q", got)
	}
}

func TestDiffReorder(t *testing.T) {
	// LCS keeps a longest common subsequence as context.
	got := Diff("1\n2\n3\n4", "2\n4\n1")
	var context []string
	for _, l := range got {
		if l.Kind == DiffContext {
			context = append(context, l.Text)
		}
	}
	if len(context) != 2 {
		t.Fatalf("context = %v in %q", context, FormatDiff(got))
	}
}

func TestDiffLargeFallback(t *testing.T) {
	// Middles far beyond the LCS cap: still a correct, complete diff.
	var oldB, newB strings.Builder
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&oldB, "old %d\n", i)
		fmt.Fprintf(&newB, "new %d\n", i)
	}
	lines := Diff(oldB.String(), newB.String())
	removed, added := 0, 0
	for _, l := range lines {
		switch l.Kind {
		case DiffRemoved:
			removed++
		case DiffAdded:
			added++
		}
	}
	if removed != 5000 || added != 5000 {
		t.Fatalf("removed=%d added=%d", removed, added)
	}
}

func TestCompare(t *testing.T) {
	s, _ := openTemp(t, Config{})
	a, _ := s.Add(Entry{Command: "ls", Output: "a\nb"})
	b, _ := s.Add(Entry{Command: "ls", Output: "a\nc"})
	lines, err := s.Compare(a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatDiff(lines); got != "  a\n- b\n+ c" {
		t.Fatalf("compare = %q", got)
	}
	if _, err := s.Compare(a.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("compare unknown err = %v", err)
	}
}

func TestExportTextAndMarkdown(t *testing.T) {
	s, _ := openTemp(t, Config{})
	e, err := s.Add(Entry{
		Command: "make test", CWD: "/home/u/proj", PaneID: "p1",
		ExitCode: intPtr(2), Output: "FAIL\n```\nnot a fence escape\n```",
		Bookmarked: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	text, err := s.ExportIDs([]string{e.ID}, FormatText)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"make test", "cwd: /home/u/proj", "exit code: 2", "FAIL", "[bookmarked]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text export missing %q:\n%s", want, text)
		}
	}

	md, err := s.ExportIDs(nil, FormatMarkdown)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## ", "make test", "- exit code: 2", "### Output"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown export missing %q:\n%s", want, md)
		}
	}
	// Content contains a ``` run, so the fence must be longer.
	if !strings.Contains(md, "````text") {
		t.Fatalf("fence not lengthened:\n%s", md)
	}

	if _, err := s.ExportIDs([]string{"nope"}, FormatText); !errors.Is(err, ErrNotFound) {
		t.Fatalf("export unknown err = %v", err)
	}
	if got := Export(nil, FormatMarkdown); got != "" {
		t.Fatalf("empty export = %q", got)
	}
}
