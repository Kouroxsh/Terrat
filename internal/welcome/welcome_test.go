package welcome

import (
	"testing"
	"time"
)

// TestFlow walks through the intro, the three questions and the hand-off.
func TestFlow(t *testing.T) {
	w, err := New(Options{Theme: "auto", FontSize: 13, Opacity: 0.95, SystemDark: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Shown()
	const W, H = 800, 500
	pix := make([]byte, W*H*4)
	snap := make([]byte, W*H*4)
	t0 := time.Unix(0, 0)
	keys := map[int]uint32{60: 'x', 120: 0xff53, 150: 0xff0d, 200: 0xff53, 230: 0xff0d, 280: 0xff53, 300: 0xff0d}
	var res Result
	var got bool
	for f := 0; f < 600 && !w.Done(); f++ {
		if k, ok := keys[f]; ok {
			w.Key(k, false)
		}
		if r, ok := w.TakeResult(); ok {
			res, got = r, true
		}
		var sn []byte
		if w.WantsTerminal() {
			sn = snap
		}
		w.Draw(pix, W, H, sn, t0.Add(time.Duration(f)*time.Second/60))
	}
	if !w.Done() || !got {
		t.Fatal("welcome did not finish")
	}
	if res.Theme != "tokyo-night" || res.FontSize != 14 || res.Opacity != 0.90 {
		t.Fatalf("result = %+v", res)
	}
}
