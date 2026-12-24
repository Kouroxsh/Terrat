package platform

type Event interface {
	isPlatformEvent()
}

type MotionNotifyEvent struct {
	EventX int16
	EventY int16
	RootX  int16
	RootY  int16
	State  uint16
}

func (MotionNotifyEvent) isPlatformEvent() {}

type ButtonPressEvent struct {
	Detail uint8
	State  uint16
	EventX int16
	EventY int16
	RootX  int16
	RootY  int16
}

func (ButtonPressEvent) isPlatformEvent() {}

type ButtonReleaseEvent struct {
	Detail uint8
	State  uint16
	EventX int16
	EventY int16
	RootX  int16
	RootY  int16
}

func (ButtonReleaseEvent) isPlatformEvent() {}

// KeyEventType distinguishes the three phases of a key. The values
// match the kitty keyboard protocol's event-type field; the zero
// value means press, so events synthesized without a type behave as
// presses.
type KeyEventType uint8

const (
	KeyPress   KeyEventType = 1
	KeyRepeat  KeyEventType = 2
	KeyRelease KeyEventType = 3
)

// KeyPressEvent is one key press, repeat or release. Despite the
// name it carries all three phases; Type says which.
//
// The platform layer reports raw key information and leaves policy to
// the app: whether a chord is a bound shortcut (keybindings lookup),
// and whether the event goes to the PTY as legacy Bytes or as a kitty
// escape code (EncodeKittyKey over KittyEvent). Action is only a
// hint naming the default action for the chord, exactly as the
// default keybindings define it; it is ActionNone for chords with no
// default. The app must not act on Action without checking the
// binding is still bound to that chord, and must not send Bytes for
// a chord it consumed as a shortcut: Bytes is always the legacy PTY
// encoding, present even when Action is set, so an unbound default
// chord (say ctrl+shift+f with search unbound) can reach the program.
//
// Releases carry the press's KeySym and alternate runes (the layout
// may have changed since), Bytes nil, Action ActionNone and Text
// empty. State is the modifier state at the event itself, adjusted
// so a modifier key's press includes its own bit and its release
// excludes it (lock keys keep the locked state). PressState is the
// State of the original press, for matching a release or repeat
// against the chord that was pressed even if modifiers were let go
// first. Detail is the xkb keycode of the physical key on both
// backends, stable across press/repeat/release of one key.
type KeyPressEvent struct {
	Detail uint8
	State  uint16
	// PressState is State as of the original press; equal to State
	// on a press.
	PressState uint16
	KeySym     uint32
	// Bytes is the legacy PTY encoding of a press or repeat, nil
	// when the legacy encoding has no form for the chord
	// (super/hyper/meta combinations, modifier keys, dead keys)
	// and always nil on release.
	Bytes  []byte
	Action ActionType
	Type   KeyEventType
	// Rune is the unshifted code point of the key in the active
	// layout group, ShiftedRune the shifted one, BaseRune the
	// unshifted code point of the same physical key in group 1
	// (the base layout). Zero when the key has no such symbol.
	Rune        rune
	ShiftedRune rune
	BaseRune    rune
	// Text is the text the press or repeat produced, after
	// dead-key composition; empty for keys that produce no text
	// and for ctrl/alt/super/hyper/meta combinations.
	Text string
}

func (KeyPressEvent) isPlatformEvent() {}

type ConfigureNotifyEvent struct {
	Width  uint16
	Height uint16
}

func (ConfigureNotifyEvent) isPlatformEvent() {}

type ExposeEvent struct{}

func (ExposeEvent) isPlatformEvent() {}

type FocusInEvent struct{}

func (FocusInEvent) isPlatformEvent() {}

type FocusOutEvent struct{}

func (FocusOutEvent) isPlatformEvent() {}

type PasteNotifyEvent struct {
	Text string
}

func (PasteNotifyEvent) isPlatformEvent() {}

type CloseRequestEvent struct{}

func (CloseRequestEvent) isPlatformEvent() {}

type MappingNotifyEvent struct{}

func (MappingNotifyEvent) isPlatformEvent() {}
