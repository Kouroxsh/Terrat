package rewind

import (
	"fmt"
	"strings"
)

// Format selects an export rendering.
type Format int

const (
	FormatText Format = iota
	FormatMarkdown
)

// Export renders entries in the given format, in the order given.
// Command, output and screen are included when present; metadata lines
// appear only for fields that are set.
func Export(entries []Entry, format Format) string {
	var b strings.Builder
	for i, e := range entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		if format == FormatMarkdown {
			exportMarkdown(&b, e)
		} else {
			exportText(&b, e)
		}
	}
	return b.String()
}

// ExportIDs renders the entries with the given IDs, in ID order.
// Empty ids exports the whole store, oldest first. An unknown ID is
// ErrNotFound rather than a silently shorter export.
func (s *Store) ExportIDs(ids []string, format Format) (string, error) {
	if len(ids) == 0 {
		return Export(s.List(), format), nil
	}
	entries := make([]Entry, 0, len(ids))
	for _, id := range ids {
		e, ok := s.Get(id)
		if !ok {
			return "", fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		entries = append(entries, e)
	}
	return Export(entries, format), nil
}

const exportTimeFormat = "2006-01-02 15:04:05"

func (e Entry) heading() string {
	h := e.Time.Format(exportTimeFormat)
	if e.Command != "" {
		// Keep the heading on one line even for multi-line commands.
		h += "  " + strings.ReplaceAll(strings.TrimSpace(e.Command), "\n", " ⏎ ")
	}
	if e.Bookmarked {
		h += "  [bookmarked]"
	}
	return h
}

func (e Entry) metadata() [][2]string {
	var meta [][2]string
	if e.CWD != "" {
		meta = append(meta, [2]string{"cwd", e.CWD})
	}
	if code, ok := e.Exit(); ok {
		meta = append(meta, [2]string{"exit code", fmt.Sprint(code)})
	}
	if e.PaneID != "" {
		meta = append(meta, [2]string{"pane", e.PaneID})
	}
	if e.SessionID != "" {
		meta = append(meta, [2]string{"session", e.SessionID})
	}
	return meta
}

func exportText(b *strings.Builder, e Entry) {
	b.WriteString("== ")
	b.WriteString(e.heading())
	b.WriteString(" ==\n")
	for _, kv := range e.metadata() {
		fmt.Fprintf(b, "%s: %s\n", kv[0], kv[1])
	}
	if e.Output != "" {
		b.WriteString("\n")
		b.WriteString(strings.TrimSuffix(e.Output, "\n"))
		b.WriteString("\n")
	}
	if e.Screen != "" {
		b.WriteString("\n[screen]\n")
		b.WriteString(strings.TrimSuffix(e.Screen, "\n"))
		b.WriteString("\n")
	}
}

func exportMarkdown(b *strings.Builder, e Entry) {
	b.WriteString("## ")
	b.WriteString(e.heading())
	b.WriteString("\n")
	for _, kv := range e.metadata() {
		fmt.Fprintf(b, "- %s: %s\n", kv[0], kv[1])
	}
	if e.Output != "" {
		b.WriteString("\n### Output\n\n")
		writeFenced(b, e.Output)
	}
	if e.Screen != "" {
		b.WriteString("\n### Screen\n\n")
		writeFenced(b, e.Screen)
	}
}

// writeFenced writes a fenced code block whose fence is longer than any
// backtick run inside the content, so captured text cannot break out.
func writeFenced(b *strings.Builder, text string) {
	text = strings.TrimSuffix(text, "\n")
	fence := strings.Repeat("`", max(3, longestBacktickRun(text)+1))
	b.WriteString(fence)
	b.WriteString("text\n")
	b.WriteString(text)
	b.WriteString("\n")
	b.WriteString(fence)
	b.WriteString("\n")
}

func longestBacktickRun(s string) int {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}
