package rewind

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// EventKind classifies an OSC 133 shell-integration marker.
type EventKind int

const (
	EventPromptStart  EventKind = iota // A: prompt begins
	EventCommandStart                  // B: prompt ends, command input begins
	EventCommandExec                   // C: command submitted, output begins
	EventCommandDone                   // D: command finished
)

func (k EventKind) String() string {
	switch k {
	case EventPromptStart:
		return "prompt-start"
	case EventCommandStart:
		return "command-start"
	case EventCommandExec:
		return "command-exec"
	case EventCommandDone:
		return "command-done"
	}
	return "unknown"
}

// Event is one OSC 133 marker with whatever the parser captured around
// it. Command is set on Exec and Done (the text echoed between B and
// C, escape sequences stripped); ExitCode and Output are set on Done.
type Event struct {
	Kind    EventKind
	Command string
	// ExitCode is the D marker's status; HasExitCode is false when the
	// shell sent D without one.
	ExitCode    int
	HasExitCode bool
	// Output is the raw byte stream between C and D, escape sequences
	// included, capped at MaxCapturedOutput. Use StripANSI for a plain
	// text approximation, or prefer the terminal grid's text when the
	// app has it. OutputTruncated reports the cap was hit.
	Output          string
	OutputTruncated bool
}

// MaxCapturedOutput bounds raw output kept per command, matching the
// terminal's own output-history limit.
const MaxCapturedOutput = 1 << 20

const (
	maxCommandBytes = 64 << 10
	maxOSCBytes     = 8 << 10
)

// Parser is a standalone OSC 133 state machine. Feed it the raw PTY
// byte stream for one pane, in any chunking; markers split across
// chunks are handled. It tracks the B..C command text and C..D output
// and emits an Event per marker. Other escape sequences (CSI, other
// OSC, DCS/APC/PM/SOS strings) are skipped correctly so they never
// pollute the captured command. A Parser is not safe for concurrent
// use; give each pane its own.
type Parser struct {
	state  parseState
	phase  capturePhase
	osc    []byte // OSC content being collected
	oscBig bool   // OSC content exceeded the cap; discard until terminator
	seq    []byte // raw bytes of the escape sequence in progress
	cmd    []byte
	out    []byte
	outCut bool
	seqCut bool // current sequence overflowed the raw-capture cap
	strip  bool // StripANSI mode: drop sequences, ignore 133 semantics
}

type parseState int

const (
	stateGround parseState = iota
	stateEsc
	stateEscIntermediate // ESC + intermediates, awaiting final byte
	stateCSI
	stateOSC
	stateOSCEsc // ESC inside OSC, expecting '\' for ST
	stateString // DCS/APC/PM/SOS payload
	stateStringEsc
)

type capturePhase int

const (
	phaseNone capturePhase = iota
	phaseCommand
	phaseOutput
)

// Reset returns the parser to its initial state, dropping any partial
// sequence and captured text.
func (p *Parser) Reset() { *p = Parser{} }

// Feed consumes one chunk of the PTY stream and returns the events it
// completed, in order.
func (p *Parser) Feed(data []byte) []Event {
	var events []Event
	for _, c := range data {
		if ev, ok := p.step(c); ok {
			events = append(events, ev)
		}
	}
	return events
}

func (p *Parser) step(c byte) (Event, bool) {
	// CAN and SUB abort any escape sequence in progress.
	if (c == 0x18 || c == 0x1a) && p.state != stateGround {
		p.flushSeqToOutput()
		p.state = stateGround
		return Event{}, false
	}
	switch p.state {
	case stateGround:
		return p.ground(c)
	case stateEsc:
		return p.esc(c)
	case stateEscIntermediate:
		p.appendSeq(c)
		if c >= 0x30 && c <= 0x7e {
			p.endSeq()
		} else if c < 0x20 || c > 0x2f {
			// Malformed; abandon the sequence and reprocess the byte.
			p.flushSeqToOutput()
			p.state = stateGround
			return p.ground(c)
		}
	case stateCSI:
		p.appendSeq(c)
		if c >= 0x40 && c <= 0x7e {
			p.endSeq()
		} else if c < 0x20 || c > 0x3f {
			p.flushSeqToOutput()
			p.state = stateGround
			return p.ground(c)
		}
	case stateOSC:
		switch c {
		case 0x07: // BEL terminates OSC
			p.appendSeq(c)
			return p.endOSC()
		case 0x1b:
			p.appendSeq(c)
			p.state = stateOSCEsc
		default:
			p.appendSeq(c)
			if len(p.osc) < maxOSCBytes {
				p.osc = append(p.osc, c)
			} else {
				p.oscBig = true
			}
		}
	case stateOSCEsc:
		if c == '\\' {
			p.appendSeq(c)
			return p.endOSC()
		}
		// Not ST: the OSC was abandoned; this ESC starts a new sequence.
		p.flushSeqToOutput()
		p.osc = p.osc[:0]
		p.oscBig = false
		p.state = stateEsc
		p.seq = append(p.seq[:0], 0x1b)
		return p.esc(c)
	case stateString:
		p.appendSeq(c)
		if c == 0x1b {
			p.state = stateStringEsc
		}
	case stateStringEsc:
		p.appendSeq(c)
		if c == '\\' {
			p.endSeq()
		} else {
			p.state = stateString
		}
	}
	return Event{}, false
}

func (p *Parser) ground(c byte) (Event, bool) {
	if c == 0x1b {
		p.state = stateEsc
		p.seq = append(p.seq[:0], c)
		return Event{}, false
	}
	switch p.phase {
	case phaseCommand:
		p.commandByte(c)
	case phaseOutput:
		p.outputByte(c)
	}
	return Event{}, false
}

func (p *Parser) esc(c byte) (Event, bool) {
	p.appendSeq(c)
	switch {
	case c == '[':
		p.state = stateCSI
	case c == ']':
		p.state = stateOSC
		p.osc = p.osc[:0]
		p.oscBig = false
	case c == 'P' || c == '_' || c == '^' || c == 'X': // DCS, APC, PM, SOS
		p.state = stateString
	case c >= 0x20 && c <= 0x2f:
		p.state = stateEscIntermediate
	case c == 0x1b:
		// A second ESC restarts the sequence; the first was output.
		p.seq = p.seq[:len(p.seq)-1]
		p.flushSeqToOutput()
		p.seq = append(p.seq[:0], 0x1b)
	default:
		// Single-character escape function (or a stray byte): done.
		p.endSeq()
	}
	return Event{}, false
}

// appendSeq records one raw byte of the sequence in progress, bounded
// so a huge DCS/APC payload cannot grow memory without limit; overflow
// only loses raw-output fidelity past the capture cap anyway.
func (p *Parser) appendSeq(c byte) {
	if len(p.seq) <= MaxCapturedOutput {
		p.seq = append(p.seq, c)
	} else {
		p.seqCut = true
	}
}

// endSeq finishes a non-OSC sequence: raw bytes join captured output,
// and are stripped from captured command text.
func (p *Parser) endSeq() {
	p.flushSeqToOutput()
	p.state = stateGround
}

func (p *Parser) flushSeqToOutput() {
	if p.phase == phaseOutput && !p.strip {
		for _, c := range p.seq {
			p.outputByte(c)
		}
		if p.seqCut {
			p.outCut = true
		}
	}
	p.seq = p.seq[:0]
	p.seqCut = false
}

// endOSC handles a completed OSC sequence. Only 133 markers produce
// events; anything else is output (or stripped command noise).
func (p *Parser) endOSC() (Event, bool) {
	content := string(p.osc)
	big := p.oscBig
	p.osc = p.osc[:0]
	p.oscBig = false
	p.state = stateGround
	if p.strip {
		p.seq = p.seq[:0]
		p.seqCut = false
		return Event{}, false
	}
	if big || (!strings.HasPrefix(content, "133;") && content != "133") {
		p.flushSeqToOutput()
		return Event{}, false
	}
	// A 133 marker is never part of the captured output.
	p.seq = p.seq[:0]
	p.seqCut = false

	rest := strings.TrimPrefix(content, "133")
	rest = strings.TrimPrefix(rest, ";")
	tag, params, _ := strings.Cut(rest, ";")
	switch tag {
	case "A":
		p.phase = phaseNone
		p.cmd = p.cmd[:0]
		p.out = p.out[:0]
		p.outCut = false
		return Event{Kind: EventPromptStart}, true
	case "B":
		p.phase = phaseCommand
		p.cmd = p.cmd[:0]
		return Event{Kind: EventCommandStart}, true
	case "C":
		p.phase = phaseOutput
		p.out = p.out[:0]
		p.outCut = false
		return Event{Kind: EventCommandExec, Command: p.commandText()}, true
	case "D":
		ev := Event{
			Kind:            EventCommandDone,
			Command:         p.commandText(),
			Output:          string(p.out),
			OutputTruncated: p.outCut,
		}
		if params != "" {
			first, _, _ := strings.Cut(params, ";")
			if code, err := strconv.Atoi(strings.TrimSpace(first)); err == nil {
				ev.ExitCode = code
				ev.HasExitCode = true
			}
		}
		p.phase = phaseNone
		p.cmd = p.cmd[:0]
		p.out = p.out[:0]
		p.outCut = false
		return ev, true
	}
	// Unknown 133 tag: ignore it, keep capturing.
	return Event{}, false
}

func (p *Parser) commandText() string {
	return strings.TrimSpace(string(p.cmd))
}

// commandByte folds one echoed input byte into the command capture:
// printables and tabs are kept, backspace erases a rune, other control
// bytes (including CR) are dropped.
func (p *Parser) commandByte(c byte) {
	switch {
	case c == 0x08 || c == 0x7f: // BS / DEL
		if len(p.cmd) > 0 {
			_, size := utf8.DecodeLastRune(p.cmd)
			p.cmd = p.cmd[:len(p.cmd)-size]
		}
	case c == '\n' || c == '\t' || c >= 0x20:
		if len(p.cmd) < maxCommandBytes {
			p.cmd = append(p.cmd, c)
		}
	}
}

func (p *Parser) outputByte(c byte) {
	if len(p.out) < MaxCapturedOutput {
		p.out = append(p.out, c)
	} else {
		p.outCut = true
	}
}

// StripANSI removes escape sequences (CSI, OSC, DCS/APC/PM/SOS, and
// single-character escapes) from s, keeping printable text, tabs and
// newlines. Backspace erases the previous rune; other control bytes,
// including CR, are dropped. It is an approximation for raw captured
// output — cursor-addressed redraws cannot be reconstructed from the
// byte stream alone.
func StripANSI(s string) string {
	var p Parser
	p.phase = phaseOutput
	p.strip = true
	// Reuse the state machine with an unbounded capture by feeding in
	// slices under the cap and draining between them.
	var b strings.Builder
	data := []byte(s)
	for len(data) > 0 {
		n := min(len(data), MaxCapturedOutput/2)
		p.Feed(data[:n])
		data = data[n:]
		b.Write(p.out)
		p.out = p.out[:0]
		p.outCut = false
	}
	// A trailing partial sequence is dropped, not emitted raw.
	raw := b.String()
	var out []byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == 0x08 || c == 0x7f:
			if len(out) > 0 {
				_, size := utf8.DecodeLastRune(out)
				out = out[:len(out)-size]
			}
		case c == '\n' || c == '\t' || c >= 0x20:
			out = append(out, c)
		}
	}
	return string(out)
}
