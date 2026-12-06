package terminal

import "testing"

func TestPrivateLeaderAndDCSAreIgnored(t *testing.T) {
	tm := New(20, 5)
	tm.Write([]byte("\x1b[3;3HX\x1b[?uY"))
	if x, y, _ := tm.Cursor(); x != 4 || y != 2 {
		t.Fatalf("CSI ? u moved cursor to (%d,%d)", x, y)
	}

	tm = New(20, 5)
	tm.Write([]byte("\x1b[>4;1mAB"))
	if c := tm.GetCell(0, 0); c.Underline || c.Bold {
		t.Fatalf("CSI > 4;1 m changed attributes: %+v", c)
	}

	tm = New(20, 5)
	tm.Write([]byte("A\x1bP+q544e\x1b\\B\x1b_x\x1b\\C"))
	if got := tm.GetRowString(0)[:3]; got != "ABC" {
		t.Fatalf("DCS/APC payload leaked: %q", got)
	}
}
