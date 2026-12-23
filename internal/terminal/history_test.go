package terminal

import "testing"

func TestOutputsWrapAndScroll(t *testing.T) {
	tr := New(8, 3)
	tr.SetOutputTracking(true)
	put := func(s string) { tr.Write([]byte(s)) }
	put("$ first")
	tr.MarkCommand()
	put("\r\n1234567890\r\nnext\r\n$ ")
	if _, got := tr.Outputs(); got != "1234567890\nnext" {
		t.Fatalf("first %q", got)
	}
	put("second")
	tr.MarkCommand()
	put("\r\noutput\r\n$ ")
	if a, b := tr.Outputs(); a != "1234567890\nnext" || b != "output" {
		t.Fatalf("pair: %q, %q", a, b)
	}
	tr.ForgetOutputs()
	if a, b := tr.Outputs(); a != "" || b != "" {
		t.Fatal("not cleared")
	}
}

func TestSemanticOutput(t *testing.T) {
	tr := New(40, 5)
	tr.SetOutputTracking(true)
	tr.Write([]byte("$ cmd\r\n\x1b]133;C\ahello 界\x1b]133;D;0\a\r\n$ "))
	if _, s := tr.Outputs(); s != "hello 界" {
		t.Fatalf("unexpected %q", s)
	}
	tr.Write([]byte("\x1b[?1049h\x1b[Hother"))
	if got := tr.ScreenText(); got != "other" {
		t.Fatal(got)
	}
	tr.Write([]byte("\x1b[?1049l"))
	if got := tr.ScreenText(); got != "$ cmd\nhello 界\n$" {
		t.Fatalf("screen %q", got)
	}
}

func TestOutputPrivacy(t *testing.T) {
	tr := New(40, 5)
	cmd := func() { tr.MarkCommand(); tr.Write([]byte("\r\n\x1b]133;C\asecret\x1b]133;D;0\a\r\n")) }
	cmd()
	if tr.output != (outputHistory{}) {
		t.Fatal("default captured data")
	}
	tr.SetOutputTracking(true)
	cmd()
	if _, s := tr.Outputs(); s != "secret" {
		t.Fatal("opt-in did not capture", s)
	}
	tr.Write([]byte("\x1b[3J"))
	if tr.output != (outputHistory{}) {
		t.Fatal("saved lines survived erase")
	}
	cmd()
	tr.SetOutputTracking(false)
	cmd()
	if tr.output != (outputHistory{}) {
		t.Fatal("output retained after opt-out")
	}
}
