package rewind

import (
	"strings"
	"testing"
)

const (
	oscA = "\x1b]133;A\x07"
	oscB = "\x1b]133;B\x07"
	oscC = "\x1b]133;C\x07"
)

func oscD(code string) string {
	if code == "" {
		return "\x1b]133;D\x07"
	}
	return "\x1b]133;D;" + code + "\x07"
}

func TestParserFullCycle(t *testing.T) {
	var p Parser
	stream := oscA + "$ " + oscB + "ls -la" + oscC + "file1\nfile2\n" + oscD("0") + oscA
	events := p.Feed([]byte(stream))
	if len(events) != 5 {
		t.Fatalf("events = %+v", events)
	}
	kinds := []EventKind{EventPromptStart, EventCommandStart, EventCommandExec, EventCommandDone, EventPromptStart}
	for i, want := range kinds {
		if events[i].Kind != want {
			t.Fatalf("event %d kind = %v, want %v", i, events[i].Kind, want)
		}
	}
	if events[2].Command != "ls -la" {
		t.Fatalf("exec command = %q", events[2].Command)
	}
	done := events[3]
	if done.Command != "ls -la" || !done.HasExitCode || done.ExitCode != 0 {
		t.Fatalf("done = %+v", done)
	}
	if done.Output != "file1\nfile2\n" {
		t.Fatalf("output = %q", done.Output)
	}
}

func TestParserByteByByteEqualsWhole(t *testing.T) {
	stream := oscA + "prompt> " + oscB + "echo hi" + oscC + "\x1b[31mhi\x1b[0m\n" + oscD("3")
	var whole Parser
	want := whole.Feed([]byte(stream))

	var drip Parser
	var got []Event
	for i := 0; i < len(stream); i++ {
		got = append(got, drip.Feed([]byte(stream[i:i+1]))...)
	}
	if len(got) != len(want) {
		t.Fatalf("drip events = %+v, whole = %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d: drip %+v, whole %+v", i, got[i], want[i])
		}
	}
	done := want[len(want)-1]
	if done.ExitCode != 3 || done.Output != "\x1b[31mhi\x1b[0m\n" {
		t.Fatalf("done = %+v", done)
	}
}

func TestParserExitCodesAndParams(t *testing.T) {
	var p Parser
	events := p.Feed([]byte(oscB + "false" + oscC + oscD("127")))
	if done := events[len(events)-1]; done.ExitCode != 127 || !done.HasExitCode {
		t.Fatalf("done = %+v", done)
	}
	// D without a code, and D with extra params after the code.
	events = p.Feed([]byte(oscB + "x" + oscC + oscD("")))
	if done := events[len(events)-1]; done.HasExitCode {
		t.Fatalf("codeless D reported a code: %+v", done)
	}
	events = p.Feed([]byte("\x1b]133;B;aid=42\x1b\\cmd\x1b]133;C\x1b\\\x1b]133;D;2;aid=42\x1b\\"))
	done := events[len(events)-1]
	if done.Command != "cmd" || done.ExitCode != 2 {
		t.Fatalf("ST-terminated with params: %+v", done)
	}
}

func TestParserCommandCleaning(t *testing.T) {
	var p Parser
	// Echoed input with a typo corrected by backspace, CSI cursor moves,
	// an OSC title change, and a bracketed-paste style sequence mixed in.
	stream := oscB + "gti\x7f\x7fit status" + "\x1b[D\x1b[C" + "\x1b]0;title\x07" + oscC + oscD("0")
	events := p.Feed([]byte(stream))
	done := events[len(events)-1]
	if done.Command != "git status" {
		t.Fatalf("command = %q", done.Command)
	}
}

func TestParserIgnoresOtherSequencesInOutput(t *testing.T) {
	var p Parser
	// APC (kitty graphics style), DCS, charset switch, and a title OSC
	// inside output must not end capture or produce events; raw output
	// keeps them verbatim.
	apc := "\x1b_Gi=1;AAAA\x1b\\"
	dcs := "\x1bPz$rg\x1b\\"
	stream := oscB + "img" + oscC + "before" + apc + dcs + "\x1b(B" + "\x1b]0;t\x07" + "after" + oscD("0")
	events := p.Feed([]byte(stream))
	if len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	done := events[2]
	want := "before" + apc + dcs + "\x1b(B" + "\x1b]0;t\x07" + "after"
	if done.Output != want {
		t.Fatalf("output = %q, want %q", done.Output, want)
	}
}

func TestParserNoShellIntegration(t *testing.T) {
	var p Parser
	if events := p.Feed([]byte("plain output \x1b[31mred\x1b[0m\n")); len(events) != 0 {
		t.Fatalf("events without markers = %+v", events)
	}
	// D without B/C still reports its exit code.
	events := p.Feed([]byte(oscD("1")))
	if len(events) != 1 || events[0].ExitCode != 1 || events[0].Command != "" {
		t.Fatalf("bare D = %+v", events)
	}
	// Unknown 133 tags are ignored, capture continues.
	events = p.Feed([]byte(oscB + "ls" + "\x1b]133;Z\x07" + oscC + "x" + oscD("0")))
	if done := events[len(events)-1]; done.Command != "ls" || done.Output != "x" {
		t.Fatalf("unknown tag broke capture: %+v", events)
	}
}

func TestParserOutputTruncation(t *testing.T) {
	var p Parser
	p.Feed([]byte(oscB + "yes" + oscC))
	p.Feed([]byte(strings.Repeat("y\n", MaxCapturedOutput)))
	events := p.Feed([]byte(oscD("0")))
	done := events[len(events)-1]
	if !done.OutputTruncated || len(done.Output) != MaxCapturedOutput {
		t.Fatalf("truncated=%v len=%d", done.OutputTruncated, len(done.Output))
	}
}

func TestParserReset(t *testing.T) {
	var p Parser
	p.Feed([]byte(oscB + "partial\x1b]13"))
	p.Reset()
	events := p.Feed([]byte("3;D;0\x07"))
	if len(events) != 0 {
		t.Fatalf("reset left partial sequence: %+v", events)
	}
}

func TestStripANSI(t *testing.T) {
	in := "\x1b[1;31mred\x1b[0m plain\r\n" +
		"\x1b]0;title\x07" + oscA + "prompt" + oscB + "ls" + oscC + "out" + oscD("0") +
		"\x1b_Gimg\x1b\\tail\x08L"
	want := "red plain\npromptlsouttaiL"
	if got := StripANSI(in); got != want {
		t.Fatalf("StripANSI = %q, want %q", got, want)
	}
	if got := StripANSI("no escapes"); got != "no escapes" {
		t.Fatalf("StripANSI plain = %q", got)
	}
	if got := StripANSI("dangling\x1b[31"); got != "dangling" {
		t.Fatalf("StripANSI dangling = %q", got)
	}
}
