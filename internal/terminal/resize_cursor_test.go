package terminal

import (
	"fmt"
	"strings"
	"testing"
)

func rowText(t *Terminal, y int) string {
	return strings.TrimRight(t.GetRowString(y), " ")
}

// A pane that is split (shrinks) and then un-split (grows) must keep the
// prompt under the cursor and must not bring back stale prompt lines.
func TestResizeShrinkGrowKeepsPromptAtCursor(t *testing.T) {
	term := New(80, 32)
	_, _ = term.Write([]byte("user@host:~$ "))

	term.Resize(80, 15)
	term.Resize(80, 32)

	x, y, _ := term.Cursor()
	if y != 0 || x != len("user@host:~$ ") {
		t.Fatalf("cursor at (%d,%d), want (13,0)", x, y)
	}
	if got := rowText(term, 0); got != "user@host:~$" {
		t.Fatalf("row 0 = %q", got)
	}
	for r := 1; r < term.Rows(); r++ {
		if got := rowText(term, r); got != "" {
			t.Fatalf("row %d should be empty, got %q", r, got)
		}
	}
	if term.ScrollbackLen() != 0 {
		t.Fatalf("scrollback = %d, want 0", term.ScrollbackLen())
	}
}

func TestResizeShrinkMovesHistoryToScrollbackAndBack(t *testing.T) {
	term := New(80, 32)
	for i := 0; i < 20; i++ {
		_, _ = term.Write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	_, _ = term.Write([]byte("$ "))

	term.Resize(80, 10)
	x, y, _ := term.Cursor()
	if y != 9 || x != 2 || rowText(term, 9) != "$" {
		t.Fatalf("after shrink: cursor (%d,%d), row9 %q", x, y, rowText(term, 9))
	}
	if rowText(term, 8) != "line 19" {
		t.Fatalf("row 8 = %q, want line 19", rowText(term, 8))
	}

	term.Resize(80, 32)
	x, y, _ = term.Cursor()
	if y != 20 || x != 2 || rowText(term, 20) != "$" || rowText(term, 0) != "line 0" {
		t.Fatalf("after grow: cursor (%d,%d), row0 %q row20 %q", x, y, rowText(term, 0), rowText(term, 20))
	}

	// Typing continues on the prompt line.
	_, _ = term.Write([]byte("exit"))
	if rowText(term, 20) != "$ exit" {
		t.Fatalf("typed text landed elsewhere: row20 %q", rowText(term, 20))
	}
}

func TestResizeNarrowerRewrapsCursorLine(t *testing.T) {
	term := New(40, 10)
	_, _ = term.Write([]byte("$ " + strings.Repeat("a", 30)))
	term.Resize(20, 10)
	x, y, _ := term.Cursor()
	if y != 1 || x != 12 {
		t.Fatalf("cursor (%d,%d), want (12,1)", x, y)
	}
	if rowText(term, 1) != strings.Repeat("a", 12) {
		t.Fatalf("row 1 = %q", rowText(term, 1))
	}
}

func TestResizeInAltScreenKeepsMainCursor(t *testing.T) {
	term := New(80, 30)
	for i := 0; i < 5; i++ {
		_, _ = term.Write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	_, _ = term.Write([]byte("$ vim"))
	_, _ = term.Write([]byte("\x1b[?1049h")) // enter alt screen
	term.Resize(80, 12)
	term.Resize(80, 30)
	_, _ = term.Write([]byte("\x1b[?1049l")) // leave alt screen
	x, y, _ := term.Cursor()
	if y != 5 || x != 5 || rowText(term, 5) != "$ vim" {
		t.Fatalf("cursor (%d,%d), row5 %q", x, y, rowText(term, 5))
	}
}
