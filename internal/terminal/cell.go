package terminal

type ColorKind int8

const (
	ColorKindDefault ColorKind = iota
	ColorKindANSI16
	ColorKindANSI256
	ColorKindRGB
)

// UnderlineStyle is the SGR underline variant selected with 4:n.
// UnderlineStyleNone means no underline; the legacy Cell.Underline bool
// mirrors style != UnderlineStyleNone so existing render code keeps working.
type UnderlineStyle uint8

const (
	UnderlineStyleNone UnderlineStyle = iota
	UnderlineStyleSingle
	UnderlineStyleDouble
	UnderlineStyleCurly
	UnderlineStyleDotted
	UnderlineStyleDashed
)

// Hyperlink is an OSC 8 link target attached to a run of cells. Cells of
// one link share a single pointer; ID is the optional id= parameter apps
// use to group disjoint runs of the same link.
type Hyperlink struct {
	ID  string
	URI string
}

type Cell struct {
	Char rune
	FG   Color
	BG   Color

	FGKind        ColorKind
	BGKind        ColorKind
	FGIdx         int16
	BGIdx         int16
	Bold          bool
	Dim           bool
	Italic        bool
	Blink         bool
	Underline     bool
	Inverse       bool
	Strikethrough bool
	Wide          bool
	Continuation  bool

	UnderlineStyle     UnderlineStyle
	UnderlineColor     Color
	UnderlineColorKind ColorKind
	UnderlineColorIdx  int16

	Link *Hyperlink

	Extra *[]rune
}

func (c Cell) ExtraRunes() []rune {
	if c.Extra == nil {
		return nil
	}
	return *c.Extra
}

func (c Cell) Equal(o Cell) bool {
	if c.Char != o.Char || c.FG != o.FG || c.BG != o.BG ||
		c.Bold != o.Bold || c.Dim != o.Dim || c.Italic != o.Italic ||
		c.Blink != o.Blink || c.Underline != o.Underline ||
		c.Inverse != o.Inverse || c.Strikethrough != o.Strikethrough ||
		c.Wide != o.Wide || c.Continuation != o.Continuation ||
		c.FGKind != o.FGKind || c.BGKind != o.BGKind ||
		c.FGIdx != o.FGIdx || c.BGIdx != o.BGIdx ||
		c.UnderlineStyle != o.UnderlineStyle ||
		c.UnderlineColor != o.UnderlineColor ||
		c.UnderlineColorKind != o.UnderlineColorKind ||
		c.UnderlineColorIdx != o.UnderlineColorIdx {
		return false
	}
	if (c.Link == nil) != (o.Link == nil) {
		return false
	}
	if c.Link != nil && *c.Link != *o.Link {
		return false
	}
	a, b := c.ExtraRunes(), o.ExtraRunes()
	if len(a) != len(b) {
		return false
	}
	for i, r := range a {
		if r != b[i] {
			return false
		}
	}
	return true
}

func EmptyCell() Cell {
	return Cell{
		Char: ' ',
		FG:   ColorDefaultFG,
		BG:   ColorDefaultBG,
	}
}
