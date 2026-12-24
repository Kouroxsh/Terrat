package render

import (
	"bytes"
	"image"
	"math"
	"os"
	"sync"
	"unicode"

	"github.com/go-text/typesetting/di"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"github.com/golang/freetype/truetype"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

type GlyphMask struct {
	Width   int
	Height  int
	OriginX int
	Alpha   []byte
	// RGBA, when set, holds straight-alpha color pixels (color emoji);
	// Alpha then mirrors its alpha channel. Blitting composites the color
	// over the cell background instead of tinting with the foreground.
	RGBA []byte
	// Clusters maps each pixel column of a shaped run to its source rune
	// index; ClusterEnds is the exclusive end of that glyph's logical span
	// (a lam-alef ligature covers two runes, a base plus harakat likewise).
	Clusters    []int
	ClusterEnds []int
}

type fallbackFont struct {
	face font.Face
	sfnt *sfnt.Font
	has  func(rune) bool
}

type FontEngine struct {
	charWidth  int
	charHeight int
	baseline   int
	face       font.Face
	ttf        *truetype.Font
	fontSize   float64

	arabic       *arabicRenderer
	arabicLoaded bool

	// gtFace is the primary font parsed for shaping (programming
	// ligatures); the freetype face above remains the rasterizer.
	gtFace *gtfont.Face
	// gtMu serializes shaping on gtFace; the face's internal caches are
	// not safe for concurrent use.
	gtMu sync.Mutex

	emoji *emojiRenderer

	mu sync.RWMutex
	// zoomMu serializes font-size changes against each other; rendering
	// only ever reads through the locked accessors and caches.
	zoomMu sync.Mutex

	fallbacks       []fallbackFont
	fallbacksLoaded bool
	fbStarted       bool
	// retired holds fallback faces replaced by a font-size change. A
	// rasterization in flight may still be drawing with one, so they are
	// closed only with the engine, never under the drawer.
	retired []font.Face

	fbMu sync.RWMutex

	asciiCache [96][2]*GlyphMask
	otherCache map[uint64]*GlyphMask

	wideCache    map[uint64]*GlyphMask
	clusterCache map[string]*GlyphMask
	ligCache     map[string]*GlyphMask
	// italicCache holds synthetic-oblique shears of cached masks, keyed
	// by the source mask. No face in the primary or fallback chain is an
	// italic face, so italic is always this shear.
	italicCache map[*GlyphMask]*GlyphMask
}

var candidateTTFFonts = []string{
	"/usr/share/fonts/truetype/hack/Hack-Regular.ttf",
	// Ligature-capable programming fonts, when installed: their GSUB
	// operator ligatures (->, =>, !=, ...) are shaped in the render path.
	"/usr/share/fonts/truetype/firacode/FiraCode-Regular.ttf",
	"/usr/share/fonts/truetype/jetbrains-mono/JetBrainsMono-Regular.ttf",
	"/usr/share/fonts/truetype/cascadia-code/CascadiaCode.ttf",
	"/usr/share/fonts/truetype/cascadia-mono/CascadiaMono.ttf",
	"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
	"/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
	"/usr/share/fonts/truetype/ubuntu/UbuntuMono-R.ttf",
	"/usr/share/fonts/truetype/freefont/FreeMono.ttf",
}

var candidateFallbackFonts = []string{
	"/usr/share/fonts/truetype/noto/NotoEmoji-Regular.ttf",
	"/usr/share/fonts/truetype/noto/NotoSansSymbols-Regular.ttf",
	"/usr/share/fonts/truetype/noto/NotoSansSymbols2-Regular.ttf",
	"/usr/share/fonts/truetype/noto/NotoSansMath-Regular.ttf",
	"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	"/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf",
	"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/truetype/freefont/FreeSans.ttf",
}

func NewFontEngine(fontSize float64) (*FontEngine, error) {
	if fontSize < 7.0 {
		fontSize = 7.0
	}
	if fontSize > 36.0 {
		fontSize = 36.0
	}
	fe := &FontEngine{
		otherCache:   make(map[uint64]*GlyphMask),
		wideCache:    make(map[uint64]*GlyphMask),
		clusterCache: make(map[string]*GlyphMask),
		ligCache:     make(map[string]*GlyphMask),
		italicCache:  make(map[*GlyphMask]*GlyphMask),
		fontSize:     fontSize,
	}

	var loadedFace font.Face
	var loadedTTF *truetype.Font
	for _, path := range candidateTTFFonts {
		if data, err := os.ReadFile(path); err == nil {
			if ttf, err := truetype.Parse(data); err == nil {
				if gt, err := gtfont.ParseTTF(bytes.NewReader(data)); err == nil {
					fe.gtFace = gt
				}
				face := truetype.NewFace(ttf, &truetype.Options{
					Size:    fontSize,
					DPI:     72,
					Hinting: font.HintingFull,
				})
				loadedFace = face
				loadedTTF = ttf
				break
			}
		}
	}

	if loadedFace != nil {
		fe.face = loadedFace
		fe.ttf = loadedTTF
		metrics := loadedFace.Metrics()

		fe.charHeight = metrics.Ascent.Ceil() + metrics.Descent.Ceil()
		fe.baseline = metrics.Ascent.Ceil()

		adv, ok := loadedFace.GlyphAdvance('M')
		if ok && adv > 0 {
			fe.charWidth = adv.Ceil()
		} else {
			fe.charWidth = 8
		}
	} else {
		fe.face = basicfont.Face7x13
		fe.charWidth = 7
		fe.charHeight = 13
		fe.baseline = 11
	}

	if fe.charWidth < 6 {
		fe.charWidth = 6
	}
	if fe.charHeight < 10 {
		fe.charHeight = 10
	}

	fe.precacheASCII()

	return fe, nil
}

func (fe *FontEngine) loadFallbacks(fontSize float64, paths []string) {
	fe.fbMu.Lock()
	if fe.fbStarted {
		fe.fbMu.Unlock()
		return
	}
	fe.fbStarted = true
	fe.fbMu.Unlock()
	defer func() {
		fe.fbMu.Lock()
		fe.fallbacksLoaded = true
		fe.fbMu.Unlock()
	}()

	if emoji := loadEmojiRenderer(); emoji != nil {
		fe.fbMu.Lock()
		fe.emoji = emoji
		fe.fbMu.Unlock()
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		col, err := opentype.ParseCollection(data)
		if err != nil {
			continue
		}

		sfntFont, err := col.Font(0)
		if err != nil {
			continue
		}
		face, err := opentype.NewFace(sfntFont, &opentype.FaceOptions{
			Size:    fontSize,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			continue
		}
		fb := fallbackFont{
			face: face,
			sfnt: sfntFont,
			has: func(r rune) bool {
				idx, err := sfntFont.GlyphIndex(&sfnt.Buffer{}, r)
				return err == nil && idx != 0
			},
		}
		fe.fbMu.Lock()
		fe.fallbacks = append(fe.fallbacks, fb)
		fe.fbMu.Unlock()
	}
}

func (fe *FontEngine) fallbackSnapshot() []fallbackFont {
	fe.fbMu.RLock()
	defer fe.fbMu.RUnlock()
	out := make([]fallbackFont, len(fe.fallbacks))
	copy(out, fe.fallbacks)
	return out
}

func (fe *FontEngine) fallbacksReady() bool {
	fe.fbMu.RLock()
	defer fe.fbMu.RUnlock()
	return fe.fallbacksLoaded
}

func (fe *FontEngine) emojiSnapshot() *emojiRenderer {
	fe.fbMu.RLock()
	defer fe.fbMu.RUnlock()
	return fe.emoji
}

// arabicRenderer returns the shaped-Arabic renderer, loading it on first
// use. Safe to call from the render path while a font-size change runs.
func (fe *FontEngine) arabicRenderer() *arabicRenderer {
	fe.mu.Lock()
	defer fe.mu.Unlock()
	if !fe.arabicLoaded {
		fe.arabic = newArabicRenderer()
		fe.arabicLoaded = true
	}
	return fe.arabic
}

// startFallbackLoad takes the size from the caller: several callers hold
// fe.mu, so reading it back through the locked accessor would deadlock.
func (fe *FontEngine) startFallbackLoad(size float64) {
	paths := append([]string(nil), candidateFallbackFonts...)
	go fe.loadFallbacks(size, paths)
}

func (fe *FontEngine) precacheASCII() {
	fe.mu.Lock()
	defer fe.mu.Unlock()
	for r := rune(32); r < 127; r++ {
		idx := int(r - 32)
		mask, _ := fe.rasterizeRune(r, false, fe.charWidth)
		fe.asciiCache[idx][0] = mask
		mask, _ = fe.rasterizeRune(r, true, fe.charWidth)
		fe.asciiCache[idx][1] = mask
	}
}

func (fe *FontEngine) CharWidth() int {
	fe.mu.RLock()
	defer fe.mu.RUnlock()
	return fe.charWidth
}

func (fe *FontEngine) CharHeight() int {
	fe.mu.RLock()
	defer fe.mu.RUnlock()
	return fe.charHeight
}

func (fe *FontEngine) Baseline() int {
	fe.mu.RLock()
	defer fe.mu.RUnlock()
	return fe.baseline
}

func (fe *FontEngine) FontSize() float64 {
	fe.mu.RLock()
	defer fe.mu.RUnlock()
	return fe.fontSize
}

func (fe *FontEngine) SetFontSize(size float64) error {
	fe.zoomMu.Lock()
	defer fe.zoomMu.Unlock()
	if size < 7.0 {
		size = 7.0
	}
	if size > 36.0 {
		size = 36.0
	}
	if fe.FontSize() == size {
		return nil
	}

	fe.mu.Lock()
	fe.fontSize = size
	if fe.ttf != nil {
		face := truetype.NewFace(fe.ttf, &truetype.Options{
			Size:    size,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if fe.face != nil && fe.face != basicfont.Face7x13 {
			_ = fe.face.Close()
		}
		fe.face = face

		metrics := face.Metrics()
		fe.charHeight = metrics.Ascent.Ceil() + metrics.Descent.Ceil()
		fe.baseline = metrics.Ascent.Ceil()

		adv, ok := face.GlyphAdvance('M')
		if ok && adv > 0 {
			fe.charWidth = adv.Ceil()
		} else {
			fe.charWidth = 8
		}
	} else {
		fe.charWidth = 7
		fe.charHeight = 13
		fe.baseline = 11
	}

	if fe.charWidth < 6 {
		fe.charWidth = 6
	}
	if fe.charHeight < 10 {
		fe.charHeight = 10
	}

	fe.otherCache = make(map[uint64]*GlyphMask)
	fe.wideCache = make(map[uint64]*GlyphMask)
	fe.clusterCache = make(map[string]*GlyphMask)
	fe.ligCache = make(map[string]*GlyphMask)
	fe.italicCache = make(map[*GlyphMask]*GlyphMask)
	arabic := fe.arabic
	fe.mu.Unlock()
	if arabic != nil {
		arabic.clearCaches()
	}
	if emoji := fe.emojiSnapshot(); emoji != nil {
		emoji.clearCache()
	}

	fe.fbMu.Lock()
	for i := range fe.fallbacks {
		if face, err := opentype.NewFace(fe.fallbacks[i].sfnt, &opentype.FaceOptions{
			Size: size, DPI: 72, Hinting: font.HintingFull,
		}); err == nil {
			fe.retired = append(fe.retired, fe.fallbacks[i].face)
			fe.fallbacks[i].face = face
		}
	}
	fe.fbMu.Unlock()
	fe.precacheASCII()
	return nil
}

func (fe *FontEngine) ZoomIn() bool {
	if fe.FontSize() >= 36.0 {
		return false
	}
	_ = fe.SetFontSize(fe.FontSize() + 1.0)
	return true
}

func (fe *FontEngine) ZoomOut() bool {
	if fe.FontSize() <= 7.0 {
		return false
	}
	_ = fe.SetFontSize(fe.FontSize() - 1.0)
	return true
}

func (fe *FontEngine) ZoomReset() bool {
	if fe.FontSize() == 13.0 {
		return false
	}
	_ = fe.SetFontSize(13.0)
	return true
}

func (fe *FontEngine) GetGlyph(r rune, bold bool) *GlyphMask {
	if unicode.Is(unicode.Arabic, r) || isInvisibleFormat(r) || r == '\u200c' || r == '\u200d' {
		// Arabic is drawn shaped, never isolated; invisible format
		// controls are shown as a visible replacement, never obeyed.
		r = unicode.ReplacementChar
	}
	boldIdx := 0
	if bold {
		boldIdx = 1
	}

	fe.mu.Lock()
	defer fe.mu.Unlock()

	if r >= 32 && r < 127 {
		idx := int(r - 32)
		mask := fe.asciiCache[idx][boldIdx]
		if mask != nil {
			return mask
		}
	}

	key := (uint64(r) << 1) | uint64(boldIdx)
	if mask, ok := fe.otherCache[key]; ok {
		return mask
	}

	mask, cacheable := fe.rasterizeRune(r, bold, fe.charWidth)
	if cacheable {
		if len(fe.otherCache) >= 4096 {
			evictQuarter(fe.otherCache)
		}
		fe.otherCache[key] = mask
	}
	return mask
}

func evictQuarter(m map[uint64]*GlyphMask) {
	n := 0
	for k := range m {
		if n%4 == 0 {
			delete(m, k)
		}
		n++
	}
}

func (fe *FontEngine) GetWideGlyph(r rune, bold bool) *GlyphMask {
	if unicode.Is(unicode.Arabic, r) || isInvisibleFormat(r) {
		r = unicode.ReplacementChar
	}
	boldIdx := 0
	if bold {
		boldIdx = 1
	}
	key := (uint64(r) << 1) | uint64(boldIdx)
	fe.mu.Lock()
	defer fe.mu.Unlock()
	if mask, ok := fe.wideCache[key]; ok {
		return mask
	}
	mask, cacheable := fe.rasterizeRune(r, bold, 2*fe.charWidth)
	if cacheable {
		if len(fe.wideCache) >= 4096 {
			evictQuarter(fe.wideCache)
		}
		fe.wideCache[key] = mask
	}
	return mask
}

func (fe *FontEngine) rasterizeRune(r rune, bold bool, width int) (*GlyphMask, bool) {
	if box := renderBoxOrBlock(r, width, fe.charHeight); box != nil {
		return box, true
	}

	// Color emoji first: a CBDT/sbix strike when an emoji font is present.
	// Until the background load finishes, an emoji result is not cached, so
	// a monochrome placeholder never sticks after the color font arrives.
	if isEmojiRune(r) {
		fe.startFallbackLoad(fe.fontSize)
		if emoji := fe.emojiSnapshot(); emoji != nil {
			if mask := emoji.shape(string(r), width, fe.charHeight, fe.fontSize); mask != nil {
				return mask, true
			}
		}
	}
	cacheable := !isEmojiRune(r) || fe.fallbacksReady()

	useFace := fe.face
	found := true
	fromFallback := false

	if r >= 128 && (fe.ttf == nil || fe.ttf.Index(r) == 0) {
		fe.startFallbackLoad(fe.fontSize)
		found = false
		for _, fb := range fe.fallbackSnapshot() {
			if fb.has(r) {
				useFace = fb.face
				found = true
				fromFallback = true
				break
			}
		}
	}

	if !found {
		return renderNotdef(width, fe.charHeight), cacheable && fe.fallbacksReady()
	}

	pad := 0
	if b, _, ok := useFace.GlyphBounds(r); ok && b.Min.X < 0 {
		pad = int((-b.Min.X + 63) >> 6)
	}
	adv := width
	if a, ok := useFace.GlyphAdvance(r); ok && a > 0 {
		adv = a.Ceil()
	}
	// Fallback and wide glyphs are centred in their cell(s); a glyph wider
	// than its cell overflows into the mask instead of being hard-clipped,
	// so an isolated symbol stays legible.
	maskWidth := width + pad
	dotX := pad
	if fromFallback || width > fe.charWidth {
		if adv > width {
			maskWidth = min(adv+pad, width+fe.charWidth+pad)
		} else {
			dotX = pad + (width-adv)/2
		}
	}

	dst := image.NewAlpha(image.Rect(0, 0, maskWidth, fe.charHeight))

	dot := fixed.P(dotX, fe.baseline)
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.Opaque,
		Face: useFace,
		Dot:  dot,
	}
	d.DrawString(string(r))

	if bold {
		d.Dot = fixed.P(dotX+1, fe.baseline)
		d.DrawString(string(r))
	}

	mask := &GlyphMask{
		Width:   maskWidth,
		Height:  fe.charHeight,
		OriginX: pad,
		Alpha:   make([]byte, maskWidth*fe.charHeight),
	}

	for y := 0; y < fe.charHeight; y++ {
		for x := 0; x < maskWidth; x++ {
			c := dst.AlphaAt(x, y)
			mask.Alpha[y*maskWidth+x] = c.A
		}
	}

	return mask, cacheable
}

// GetClusterGlyph draws a base rune with its attached zero-width runes:
// combining accents, keycap, variation selectors, tag characters. Before
// this, the canvas drew only the base and silently dropped every mark, so
// "e\u0301" lost its accent and "❤️" its emoji presentation.
func (fe *FontEngine) GetClusterGlyph(r rune, extras []rune, bold, wide bool) *GlyphMask {
	// Keep only marks that can change the picture.
	var marks []rune
	for _, m := range extras {
		if isInvisibleFormat(m) || m == '\u200c' || m == '\u200d' || m == '\ufe0e' {
			continue
		}
		marks = append(marks, m)
	}
	if len(marks) == 0 {
		if wide {
			return fe.GetWideGlyph(r, bold)
		}
		return fe.GetGlyph(r, bold)
	}
	key := string(r) + string(marks)
	if bold {
		key += "\x01"
	}
	if wide {
		key += "\x02"
	}
	fe.mu.Lock()
	if mask, ok := fe.clusterCache[key]; ok {
		fe.mu.Unlock()
		return mask
	}
	fe.mu.Unlock()

	width := fe.CharWidth()
	if wide {
		width *= 2
	}
	// Emoji presentation, keycap and tag-flag sequences shape to one glyph
	// in the emoji font when it has one.
	var mask *GlyphMask
	fe.startFallbackLoad(fe.FontSize())
	if emoji := fe.emojiSnapshot(); emoji != nil {
		mask = emoji.shape(string(r)+string(marks), width, fe.CharHeight(), fe.FontSize())
	}
	if mask == nil {
		var base *GlyphMask
		if wide {
			base = fe.GetWideGlyph(r, bold)
		} else {
			base = fe.GetGlyph(r, bold)
		}
		if base.RGBA != nil {
			mask = base
		} else {
			mask = &GlyphMask{
				Width: base.Width, Height: base.Height, OriginX: base.OriginX,
				Alpha: append([]byte(nil), base.Alpha...),
			}
			for _, m := range marks {
				if isVariationSelector(m) || isTagRune(m) || isSkinTone(m) {
					continue
				}
				overlay := fe.GetGlyph(m, bold)
				if overlay == nil || overlay.RGBA != nil {
					continue
				}
				// Align by origin so a mark drawn with left padding lands
				// on the base it belongs to.
				dx := base.OriginX - overlay.OriginX
				for y := 0; y < min(mask.Height, overlay.Height); y++ {
					for x := 0; x < overlay.Width; x++ {
						tx := x + dx
						if tx < 0 || tx >= mask.Width {
							continue
						}
						if a := overlay.Alpha[y*overlay.Width+x]; a > mask.Alpha[y*mask.Width+tx] {
							mask.Alpha[y*mask.Width+tx] = a
						}
					}
				}
			}
		}
	}

	fe.mu.Lock()
	if len(fe.clusterCache) >= 4096 {
		clear(fe.clusterCache)
	}
	// Do not pin a monochrome result taken before the emoji font loaded.
	if fe.fallbacksReady() || !isEmojiRune(r) {
		fe.clusterCache[key] = mask
	}
	fe.mu.Unlock()
	return mask
}

// italicShift is the horizontal shear of a synthetic oblique at row y:
// rows above the baseline lean right, descenders lean left, at about
// 11 degrees.
func italicShift(y, baseline int) int {
	return int(math.Round(float64(baseline-y) * 0.2))
}

// ItalicMask returns mask sheared into a synthetic oblique. The primary
// and fallback chains load only regular faces, so there is no true
// italic face to select; shearing the rasterised glyph is what most
// terminals do in that case. The result is wider than the source (the
// lean overflows the cell a little, as a real italic would) and is
// cached by source mask. Colour glyphs shear their RGBA too.
func (fe *FontEngine) ItalicMask(mask *GlyphMask) *GlyphMask {
	if mask == nil || mask.Width <= 0 || mask.Height <= 0 || len(mask.Alpha) < mask.Width*mask.Height {
		return mask
	}
	fe.mu.Lock()
	defer fe.mu.Unlock()
	if sheared, ok := fe.italicCache[mask]; ok {
		return sheared
	}
	minShift, maxShift := 0, 0
	for y := 0; y < mask.Height; y++ {
		s := italicShift(y, fe.baseline)
		minShift = min(minShift, s)
		maxShift = max(maxShift, s)
	}
	width := mask.Width + maxShift - minShift
	out := &GlyphMask{
		Width:   width,
		Height:  mask.Height,
		OriginX: mask.OriginX - minShift,
		Alpha:   make([]byte, width*mask.Height),
	}
	if mask.RGBA != nil && len(mask.RGBA) >= mask.Width*mask.Height*4 {
		out.RGBA = make([]byte, width*mask.Height*4)
	}
	for y := 0; y < mask.Height; y++ {
		dx := italicShift(y, fe.baseline) - minShift
		copy(out.Alpha[y*width+dx:], mask.Alpha[y*mask.Width:(y+1)*mask.Width])
		if out.RGBA != nil {
			copy(out.RGBA[(y*width+dx)*4:], mask.RGBA[y*mask.Width*4:(y+1)*mask.Width*4])
		}
	}
	if len(fe.italicCache) >= 4096 {
		clear(fe.italicCache)
	}
	fe.italicCache[mask] = out
	return out
}

// GetEmojiSequenceMask shapes a multi-cell emoji sequence (ZWJ family, flag
// pair, skin-tone pair) into one glyph spanning width cells. It returns nil
// when no emoji font provides a single glyph, leaving the caller to draw the
// components in their own cells.
func (fe *FontEngine) GetEmojiSequenceMask(text string, widthCells int) *GlyphMask {
	fe.startFallbackLoad(fe.FontSize())
	emoji := fe.emojiSnapshot()
	if emoji == nil {
		return nil
	}
	return emoji.shape(text, widthCells*fe.CharWidth(), fe.CharHeight(), fe.FontSize())
}

// ligatureOperators are the ASCII sequences worth shaping: if the primary
// font provides a GSUB ligature for one and its advance still fills exactly
// the cells the characters occupy, the ligature is drawn; otherwise the
// ordinary per-cell glyphs are used. Identifiers are never shaped, so code
// alignment cannot shift.
var ligatureOperators = []string{
	"<=>", "===", "!==", "->>", "<<=", ">>=", "...", "<->", ":::", "=>>",
	"->", "=>", "!=", "==", ">=", "<=", "&&", "||", "::", "++", "--",
	"+=", "-=", "*=", "/=", "%=", "<<", ">>", "**", "//", "/*", "*/",
	"##", "<|", "|>", "<-", "|=", "&=", "^=", "~=", "??", "?.", ":=",
	"fi", "fl", "ff",
}

// LigatureMask returns the shaped mask for text when the primary font has a
// real ligature for it that preserves the cell grid, else nil.
func (fe *FontEngine) LigatureMask(text string, bold bool) *GlyphMask {
	fe.mu.Lock()
	gtFace, charW, charH, baseline, size := fe.gtFace, fe.charWidth, fe.charHeight, fe.baseline, fe.fontSize
	if mask, ok := fe.ligCache[text]; ok {
		fe.mu.Unlock()
		return mask
	}
	fe.mu.Unlock()
	if gtFace == nil {
		return nil
	}
	fe.gtMu.Lock()
	mask := shapeLigatureMask(gtFace, text, size, charW, charH, baseline)
	fe.gtMu.Unlock()
	fe.mu.Lock()
	if len(fe.ligCache) >= 1024 {
		clear(fe.ligCache)
	}
	fe.ligCache[text] = mask
	fe.mu.Unlock()
	return mask
}

// shapeLigatureMask is LigatureMask against an explicit face, for tests with
// fonts that are not the installed primary.
func shapeLigatureMask(face *gtfont.Face, text string, size float64, charW, charH, baseline int) *GlyphMask {
	rs := []rune(text)
	if len(rs) < 2 {
		return nil
	}
	direction := di.DirectionLTR
	if script := language.LookupScript(rs[0]); script == language.Arabic || script == language.Hebrew {
		direction = di.DirectionRTL
	}
	var shaper shaping.HarfbuzzShaper
	out := shaper.Shape(shaping.Input{
		Text: rs, RunEnd: len(rs), Face: face, Direction: direction,
		Size: fixed.Int26_6(size * 64), Script: language.LookupScript(rs[0]),
		FontFeatures: shapingFeatures,
	})
	if len(out.Glyphs) == 0 {
		return nil
	}
	// A ligature either merges glyphs or substitutes different ones.
	merged := len(out.Glyphs) < len(rs)
	substituted := false
	if len(out.Glyphs) == len(rs) {
		for i, g := range out.Glyphs {
			if nominal, ok := face.NominalGlyph(rs[i]); ok && g.GlyphID != nominal {
				substituted = true
			}
		}
	}
	if !merged && !substituted {
		return nil
	}
	var advance float32
	for _, g := range out.Glyphs {
		if g.GlyphID == 0 {
			return nil
		}
		advance += float32(g.XAdvance) / 64
	}
	want := float32(len(rs) * charW)
	if advance <= 0 || math.Abs(float64(advance-want)) > math.Max(1.5, float64(want)*0.08) {
		return nil // would break the grid; keep per-cell glyphs
	}
	width := len(rs) * charW
	maskImg := image.NewAlpha(image.Rect(0, 0, width, charH))
	v := vector.NewRasterizer(width, charH)
	scale := float32(size) / float32(face.Upem())
	scaleX := want / advance
	clusters := make([]int, width)
	clusterEnds := make([]int, width)
	for i := range clusters {
		clusters[i], clusterEnds[i] = -1, -1
	}
	pen := float32(0)
	for gi, g := range out.Glyphs {
		end := len(rs)
		if gi+1 < len(out.Glyphs) {
			end = out.Glyphs[gi+1].ClusterIndex
		}
		x0 := max(0, int(pen*scaleX))
		x1 := min(width, int(math.Ceil(float64((pen+float32(g.XAdvance)/64)*scaleX))))
		for x := x0; x < x1; x++ {
			clusters[x] = g.ClusterIndex
			clusterEnds[x] = end
		}
		if outline, ok := face.GlyphData(g.GlyphID).(gtfont.GlyphOutline); ok {
			x := (pen + float32(g.XOffset)/64) * scaleX
			y := float32(baseline) - float32(g.YOffset)/64
			for _, seg := range outline.Segments {
				p := func(i int) (float32, float32) {
					return x + seg.Args[i].X*scale*scaleX, y - seg.Args[i].Y*scale
				}
				switch seg.Op {
				case ot.SegmentOpMoveTo:
					a, b := p(0)
					v.MoveTo(a, b)
				case ot.SegmentOpLineTo:
					a, b := p(0)
					v.LineTo(a, b)
				case ot.SegmentOpQuadTo:
					a, b := p(0)
					c, d := p(1)
					v.QuadTo(a, b, c, d)
				case ot.SegmentOpCubeTo:
					a, b := p(0)
					c, d := p(1)
					e, f := p(2)
					v.CubeTo(a, b, c, d, e, f)
				}
			}
		}
		pen += float32(g.XAdvance) / 64
	}
	v.Draw(maskImg, maskImg.Bounds(), image.Opaque, image.Point{})
	return &GlyphMask{Width: width, Height: charH, Alpha: maskImg.Pix, Clusters: clusters, ClusterEnds: clusterEnds}
}

func (fe *FontEngine) Close() {
	fe.mu.Lock()
	face := fe.face
	fe.mu.Unlock()
	if face != nil && face != basicfont.Face7x13 {
		_ = face.Close()
	}
	for _, fb := range fe.fallbackSnapshot() {
		if fb.face != nil && fb.face != basicfont.Face7x13 {
			_ = fb.face.Close()
		}
	}
	fe.fbMu.Lock()
	retired := fe.retired
	fe.retired = nil
	fe.fbMu.Unlock()
	for _, face := range retired {
		_ = face.Close()
	}
}

func renderBoxOrBlock(r rune, w, h int) *GlyphMask {
	if w <= 0 || h <= 0 {
		return nil
	}

	mask := &GlyphMask{
		Width:  w,
		Height: h,
		Alpha:  make([]byte, w*h),
	}

	setPixel := func(x, y int, alpha byte) {
		if x >= 0 && x < w && y >= 0 && y < h {
			mask.Alpha[y*w+x] = alpha
		}
	}
	fillRect := func(x0, y0, x1, y1 int, alpha byte) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				setPixel(x, y, alpha)
			}
		}
	}

	if r >= 0x2580 && r <= 0x259f {
		switch r {
		case 0x2588:
			fillRect(0, 0, w, h, 0xff)
			return mask
		case 0x2580:
			fillRect(0, 0, w, h/2, 0xff)
			return mask
		case 0x2584:
			fillRect(0, h/2, w, h, 0xff)
			return mask
		case 0x258c:
			fillRect(0, 0, w/2, h, 0xff)
			return mask
		case 0x2590:
			fillRect(w/2, 0, w, h, 0xff)
			return mask
		case 0x2594:
			fillRect(0, 0, w, (h+7)/8, 0xff)
			return mask
		case 0x2595:
			fillRect(w-(w+7)/8, 0, w, h, 0xff)
			return mask
		case 0x2591:
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if (x+y)%4 == 0 {
						setPixel(x, y, 0xff)
					}
				}
			}
			return mask
		case 0x2592:
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if (x+y)%2 == 0 {
						setPixel(x, y, 0xff)
					}
				}
			}
			return mask
		case 0x2593:
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if (x+y)%4 != 0 {
						setPixel(x, y, 0xff)
					}
				}
			}
			return mask
		}
		if r >= 0x2581 && r <= 0x2587 {
			eighths := int(r - 0x2580)
			blockH := (h * eighths) / 8
			if blockH < 1 {
				blockH = 1
			}
			fillRect(0, h-blockH, w, h, 0xff)
			return mask
		}
		if r >= 0x2589 && r <= 0x258f {
			eighths := 8 - int(r-0x2588)
			blockW := (w * eighths) / 8
			if blockW < 1 {
				blockW = 1
			}
			fillRect(0, 0, blockW, h, 0xff)
			return mask
		}
	}

	if r >= 0x2500 && r <= 0x257f {
		var up, down, left, right int
		switch r {
		case 0x2500:
			left, right = 1, 1
		case 0x2501:
			left, right = 2, 2
		case 0x2502:
			up, down = 1, 1
		case 0x2503:
			up, down = 2, 2
		case 0x2508:
			left, right = 1, 1
		case 0x2509:
			left, right = 2, 2
		case 0x250A:
			up, down = 1, 1
		case 0x250B:
			up, down = 2, 2
		case 0x250C:
			down, right = 1, 1
		case 0x250D:
			down, right = 1, 2
		case 0x250E:
			down, right = 2, 1
		case 0x250F:
			down, right = 2, 2
		case 0x2510:
			down, left = 1, 1
		case 0x2511:
			down, left = 1, 2
		case 0x2512:
			down, left = 2, 1
		case 0x2513:
			down, left = 2, 2
		case 0x2514:
			up, right = 1, 1
		case 0x2515:
			up, right = 1, 2
		case 0x2516:
			up, right = 2, 1
		case 0x2517:
			up, right = 2, 2
		case 0x2518:
			up, left = 1, 1
		case 0x2519:
			up, left = 1, 2
		case 0x251A:
			up, left = 2, 1
		case 0x251B:
			up, left = 2, 2
		case 0x251C:
			up, down, right = 1, 1, 1
		case 0x251D:
			up, down, right = 1, 1, 2
		case 0x251E:
			up, down, right = 2, 1, 1
		case 0x251F:
			up, down, right = 1, 2, 1
		case 0x2520:
			up, down, right = 2, 2, 1
		case 0x2523:
			up, down, right = 2, 2, 2
		case 0x2524:
			up, down, left = 1, 1, 1
		case 0x2525:
			up, down, left = 1, 1, 2
		case 0x2528:
			up, down, left = 2, 2, 1
		case 0x252B:
			up, down, left = 2, 2, 2
		case 0x252C:
			down, left, right = 1, 1, 1
		case 0x252F:
			down, left, right = 1, 2, 2
		case 0x2530:
			down, left, right = 2, 1, 1
		case 0x2533:
			down, left, right = 2, 2, 2
		case 0x2534:
			up, left, right = 1, 1, 1
		case 0x2537:
			up, left, right = 1, 2, 2
		case 0x2538:
			up, left, right = 2, 1, 1
		case 0x253B:
			up, left, right = 2, 2, 2
		case 0x253C:
			up, down, left, right = 1, 1, 1, 1
		case 0x253F:
			up, down, left, right = 1, 1, 2, 2
		case 0x2542:
			up, down, left, right = 2, 2, 1, 1
		case 0x254B:
			up, down, left, right = 2, 2, 2, 2
		case 0x254C:
			left, right = 1, 1
		case 0x254D:
			left, right = 2, 2
		case 0x254E:
			up, down = 1, 1
		case 0x254F:
			up, down = 2, 2
		case 0x2550:
			left, right = 3, 3
		case 0x2551:
			up, down = 3, 3
		case 0x2552:
			down, right = 1, 3
		case 0x2553:
			down, right = 3, 1
		case 0x2554:
			down, right = 3, 3
		case 0x2555:
			down, left = 1, 3
		case 0x2556:
			down, left = 3, 1
		case 0x2557:
			down, left = 3, 3
		case 0x2558:
			up, right = 1, 3
		case 0x2559:
			up, right = 3, 1
		case 0x255A:
			up, right = 3, 3
		case 0x255B:
			up, left = 1, 3
		case 0x255C:
			up, left = 3, 1
		case 0x255D:
			up, left = 3, 3
		case 0x255E:
			up, down, right = 1, 1, 3
		case 0x255F:
			up, down, right = 3, 3, 1
		case 0x2560:
			up, down, right = 3, 3, 3
		case 0x2561:
			up, down, left = 1, 1, 3
		case 0x2562:
			up, down, left = 3, 3, 1
		case 0x2563:
			up, down, left = 3, 3, 3
		case 0x2564:
			down, left, right = 1, 3, 3
		case 0x2565:
			down, left, right = 3, 1, 1
		case 0x2566:
			down, left, right = 3, 3, 3
		case 0x2567:
			up, left, right = 1, 3, 3
		case 0x2568:
			up, left, right = 3, 1, 1
		case 0x2569:
			up, left, right = 3, 3, 3
		case 0x256A:
			up, down, left, right = 1, 1, 3, 3
		case 0x256B:
			up, down, left, right = 3, 3, 1, 1
		case 0x256C:
			up, down, left, right = 3, 3, 3, 3
		case 0x256D:
			down, right = 1, 1
		case 0x256E:
			down, left = 1, 1
		case 0x256F:
			up, left = 1, 1
		case 0x2570:
			up, right = 1, 1
		case 0x2574:
			left = 1
		case 0x2575:
			up = 1
		case 0x2576:
			right = 1
		case 0x2577:
			down = 1
		case 0x2578:
			left = 2
		case 0x2579:
			up = 2
		case 0x257A:
			right = 2
		case 0x257B:
			down = 2
		default:
			return nil
		}

		midX := w / 2
		midY := h / 2

		drawLine := func(mode int, x0, y0, x1, y1 int, isHoriz bool) {
			switch mode {
			case 0:
				return
			case 1:
				if isHoriz {
					fillRect(x0, midY, x1, midY+1, 0xff)
				} else {
					fillRect(midX, y0, midX+1, y1, 0xff)
				}
			case 2:
				if isHoriz {
					fillRect(x0, midY-1, x1, midY+1, 0xff)
				} else {
					fillRect(midX-1, y0, midX+1, y1, 0xff)
				}
			case 3:
				if isHoriz {
					fillRect(x0, midY-2, x1, midY-1, 0xff)
					fillRect(x0, midY+1, x1, midY+2, 0xff)
				} else {
					fillRect(midX-2, y0, midX-1, y1, 0xff)
					fillRect(midX+1, y0, midX+2, y1, 0xff)
				}
			}
		}

		drawLine(up, midX, 0, midX+1, midY+1, false)
		drawLine(down, midX, midY, midX+1, h, false)
		drawLine(left, 0, midY, midX+1, midY+1, true)
		drawLine(right, midX, midY, w, midY+1, true)
		return mask
	}

	return nil
}

func renderNotdef(w, h int) *GlyphMask {
	if w <= 0 || h <= 0 {
		return nil
	}
	mask := &GlyphMask{
		Width:  w,
		Height: h,
		Alpha:  make([]byte, w*h),
	}
	set := func(x, y int) {
		if x >= 0 && x < w && y >= 0 && y < h {
			mask.Alpha[y*w+x] = 0xff
		}
	}

	for x := 1; x < w-1; x++ {
		set(x, 1)
		set(x, h-2)
	}
	for y := 1; y < h-1; y++ {
		set(1, y)
		set(w-2, y)
	}
	return mask
}

func DrawGlyphBlit(buf []byte, stride int, cellX, cellY int, mask *GlyphMask, fgPixel, bgPixel uint32, underline bool, baseline int) {
	if mask == nil || stride <= 0 || mask.Width <= 0 || mask.Height <= 0 || len(mask.Alpha) < mask.Width*mask.Height {
		return
	}
	width := mask.Width
	height := mask.Height

	originX := cellX - mask.OriginX
	cellW := mask.Width - mask.OriginX

	fgR := byte(fgPixel >> 16)
	fgG := byte(fgPixel >> 8)
	fgB := byte(fgPixel)

	bgR := byte(bgPixel >> 16)
	bgG := byte(bgPixel >> 8)
	bgB := byte(bgPixel)

	for y := 0; y < height; y++ {
		py := cellY + y
		if py < 0 || py >= len(buf)/stride {
			continue
		}
		startX := max(0, -originX)
		endX := min(width, stride/4-originX)
		if startX >= endX {
			continue
		}
		bufRowOffset := py * stride
		maskRowOffset := y * width

		for x := startX; x < endX; x++ {
			pixelOffset := bufRowOffset + (originX+x)*4

			alpha := int(mask.Alpha[maskRowOffset+x])
			if mask.RGBA != nil {
				// Color glyph (emoji): composite its own colors over the
				// cell background; foreground tint does not apply.
				inv := 255 - alpha
				ci := (maskRowOffset + x) * 4
				buf[pixelOffset+0] = byte((int(mask.RGBA[ci+2])*alpha + int(bgB)*inv) / 255)
				buf[pixelOffset+1] = byte((int(mask.RGBA[ci+1])*alpha + int(bgG)*inv) / 255)
				buf[pixelOffset+2] = byte((int(mask.RGBA[ci+0])*alpha + int(bgR)*inv) / 255)
				buf[pixelOffset+3] = 0xff
				continue
			}
			if alpha == 0 {
				if x < mask.OriginX {
					continue
				}
				buf[pixelOffset+0] = bgB
				buf[pixelOffset+1] = bgG
				buf[pixelOffset+2] = bgR
				buf[pixelOffset+3] = 0xff
			} else if alpha >= 255 {
				buf[pixelOffset+0] = fgB
				buf[pixelOffset+1] = fgG
				buf[pixelOffset+2] = fgR
				buf[pixelOffset+3] = 0xff
			} else {
				inv := 255 - alpha
				outB := byte((int(fgB)*alpha + int(bgB)*inv) / 255)
				outG := byte((int(fgG)*alpha + int(bgG)*inv) / 255)
				outR := byte((int(fgR)*alpha + int(bgR)*inv) / 255)

				buf[pixelOffset+0] = outB
				buf[pixelOffset+1] = outG
				buf[pixelOffset+2] = outR
				buf[pixelOffset+3] = 0xff
			}
		}
	}

	if underline && baseline+1 >= 0 && baseline+1 < height && cellY+baseline+1 >= 0 && cellY+baseline+1 < len(buf)/stride {
		py := cellY + baseline + 1
		bufRowOffset := py * stride
		startX := max(0, -cellX)
		endX := min(cellW, stride/4-cellX)
		for x := startX; x < endX; x++ {
			pixelOffset := bufRowOffset + (cellX+x)*4
			buf[pixelOffset+0] = fgB
			buf[pixelOffset+1] = fgG
			buf[pixelOffset+2] = fgR
			buf[pixelOffset+3] = 0xff
		}
	}
}

func FillRect(buf []byte, stride int, x, y, w, h int, pixel uint32) {
	if w <= 0 || h <= 0 || stride <= 0 {
		return
	}
	b := byte(pixel)
	g := byte(pixel >> 8)
	r := byte(pixel >> 16)
	startX := max(0, x)
	endX := min(stride/4, x+w)
	if startX >= endX {
		return
	}
	startY := max(0, y)
	endY := min(len(buf)/stride, y+h)
	if startY >= endY {
		return
	}
	first := startY*stride + startX*4
	rowBytes := (endX - startX) * 4
	for p := first; p < first+rowBytes; p += 4 {
		buf[p+0] = b
		buf[p+1] = g
		buf[p+2] = r
		buf[p+3] = 0xff
	}
	for py := startY + 1; py < endY; py++ {
		offset := py*stride + startX*4
		copy(buf[offset:offset+rowBytes], buf[first:first+rowBytes])
	}
}

// DrawString draws a whole string for chrome and overlays (tab titles,
// search bar, diagnostics): grapheme clusters advance by their real cell
// width, Arabic/Persian segments are shaped right-to-left instead of
// showing replacement boxes, and invisible format controls are shown as a
// visible replacement rather than obeyed.
func (fe *FontEngine) DrawString(buf []byte, stride int, startX, startY int, text string, fgPixel, bgPixel uint32, bold bool) {
	fe.drawString(buf, stride, startX, startY, text, fgPixel, bgPixel, bold, false)
}

func (fe *FontEngine) drawString(buf []byte, stride int, startX, startY int, text string, fgPixel, bgPixel uint32, bold, transparent bool) {
	charW := fe.CharWidth()
	baseline := fe.Baseline()
	blit := func(x int, mask *GlyphMask) {
		if transparent {
			DrawGlyphBlitTransparent(buf, stride, x, startY, mask, fgPixel, false, baseline)
		} else {
			DrawGlyphBlit(buf, stride, x, startY, mask, fgPixel, bgPixel, false, baseline)
		}
	}

	rs := []rune(text)
	// Map rune indices to clusters so RTL spans (rune-based) and cluster
	// widths (cell-based) can be walked together.
	clusters := graphemeClusters(text)
	clusterRuneStart := make([]int, len(clusters))
	{
		n := 0
		for i, c := range clusters {
			clusterRuneStart[i] = n
			n += len([]rune(c))
		}
	}
	var spans []rtlSpan
	if arabic := fe.arabicRendererIfNeeded(rs); arabic != nil {
		spans = rtlSpans(rs, arabic.hasGlyph)
	}
	spanAt := func(runeIdx int) *rtlSpan {
		for i := range spans {
			if runeIdx >= spans[i].start && runeIdx < spans[i].end {
				return &spans[i]
			}
		}
		return nil
	}

	curX := startX
	for ci, cluster := range clusters {
		runeIdx := clusterRuneStart[ci]
		if span := spanAt(runeIdx); span != nil {
			if runeIdx != span.start {
				continue // drawn with the span
			}
			segment := string(rs[span.start:span.end])
			cells := 0
			for _, c := range graphemeClusters(segment) {
				cells += clusterWidth(c)
			}
			if cells < 1 {
				cells = 1
			}
			arabic := fe.arabicRenderer()
			mask := arabic.shape(segment, cells*charW, fe.CharHeight(),
				baseline-arabic.baselineLift(fe.FontSize()), fe.FontSize())
			blit(curX, mask)
			curX += cells * charW
			continue
		}
		crs := []rune(cluster)
		w := clusterWidth(cluster)
		if w == 0 {
			// A standalone mark overlays the previous cell.
			mask := fe.GetClusterGlyph(crs[0], crs[1:], bold, false)
			blit(curX-charW, mask)
			continue
		}
		mask := fe.GetClusterGlyph(crs[0], crs[1:], bold, w == 2)
		blit(curX, mask)
		curX += w * charW
	}
}

// arabicRendererIfNeeded loads the Arabic renderer only when the text
// actually contains Arabic-script runes.
func (fe *FontEngine) arabicRendererIfNeeded(rs []rune) *arabicRenderer {
	for _, r := range rs {
		if arabicRune(r) {
			return fe.arabicRenderer()
		}
	}
	return nil
}

func DrawGlyphBlitTransparent(buf []byte, stride int, cellX, cellY int, mask *GlyphMask, fgPixel uint32, underline bool, baseline int) {
	if mask == nil || stride <= 0 || mask.Width <= 0 || mask.Height <= 0 || len(mask.Alpha) < mask.Width*mask.Height {
		return
	}
	width := mask.Width
	height := mask.Height

	originX := cellX - mask.OriginX
	cellW := mask.Width - mask.OriginX

	fgR := byte(fgPixel >> 16)
	fgG := byte(fgPixel >> 8)
	fgB := byte(fgPixel)

	for y := 0; y < height; y++ {
		py := cellY + y
		if py < 0 || py >= len(buf)/stride {
			continue
		}
		startX := max(0, -originX)
		endX := min(width, stride/4-originX)
		if startX >= endX {
			continue
		}
		bufRowOffset := py * stride
		maskRowOffset := y * width

		for x := startX; x < endX; x++ {
			alpha := int(mask.Alpha[maskRowOffset+x])
			if alpha == 0 {
				continue
			}
			pixelOffset := bufRowOffset + (originX+x)*4
			if mask.RGBA != nil {
				inv := 255 - alpha
				ci := (maskRowOffset + x) * 4
				buf[pixelOffset+0] = byte((int(mask.RGBA[ci+2])*alpha + int(buf[pixelOffset+0])*inv) / 255)
				buf[pixelOffset+1] = byte((int(mask.RGBA[ci+1])*alpha + int(buf[pixelOffset+1])*inv) / 255)
				buf[pixelOffset+2] = byte((int(mask.RGBA[ci+0])*alpha + int(buf[pixelOffset+2])*inv) / 255)
				buf[pixelOffset+3] = 0xff
				continue
			}

			if alpha >= 255 {
				buf[pixelOffset+0] = fgB
				buf[pixelOffset+1] = fgG
				buf[pixelOffset+2] = fgR
				buf[pixelOffset+3] = 0xff
			} else {
				inv := 255 - alpha
				buf[pixelOffset+0] = byte((int(fgB)*alpha + int(buf[pixelOffset+0])*inv) / 255)
				buf[pixelOffset+1] = byte((int(fgG)*alpha + int(buf[pixelOffset+1])*inv) / 255)
				buf[pixelOffset+2] = byte((int(fgR)*alpha + int(buf[pixelOffset+2])*inv) / 255)
				buf[pixelOffset+3] = 0xff
			}
		}
	}

	if underline && baseline+1 >= 0 && baseline+1 < height && cellY+baseline+1 >= 0 && cellY+baseline+1 < len(buf)/stride {
		py := cellY + baseline + 1
		bufRowOffset := py * stride
		startX := max(0, -cellX)
		endX := min(cellW, stride/4-cellX)
		for x := startX; x < endX; x++ {
			pixelOffset := bufRowOffset + (cellX+x)*4
			buf[pixelOffset+0] = fgB
			buf[pixelOffset+1] = fgG
			buf[pixelOffset+2] = fgR
			buf[pixelOffset+3] = 0xff
		}
	}
}

func MinecraftShadow(pixel uint32) uint32 {
	r := ((pixel >> 16) & 0xff) / 4
	g := ((pixel >> 8) & 0xff) / 4
	b := (pixel & 0xff) / 4
	return (r << 16) | (g << 8) | b
}

func (fe *FontEngine) DrawStringShadow(buf []byte, stride int, startX, startY int, text string, fgPixel, shadowPixel uint32, bold bool) {
	fe.drawString(buf, stride, startX+1, startY+1, text, shadowPixel, 0, bold, true)
	fe.drawString(buf, stride, startX, startY, text, fgPixel, 0, bold, true)
}

func DrawHLine(buf []byte, stride int, x, y, width int, pixel uint32) {
	if stride <= 0 || y < 0 || y >= len(buf)/stride || width <= 0 {
		return
	}
	b := byte(pixel)
	g := byte(pixel >> 8)
	r := byte(pixel >> 16)
	rowOffset := y * stride
	for px := max(0, x); px < min(stride/4, x+width); px++ {
		p := rowOffset + px*4
		buf[p+0] = b
		buf[p+1] = g
		buf[p+2] = r
		buf[p+3] = 0xff
	}
}

func DrawVLine(buf []byte, stride int, x, y, height int, pixel uint32) {
	if stride <= 0 || x < 0 || x >= stride/4 || height <= 0 {
		return
	}
	b := byte(pixel)
	g := byte(pixel >> 8)
	r := byte(pixel >> 16)
	for py := max(0, y); py < min(len(buf)/stride, y+height); py++ {
		p := py*stride + x*4
		buf[p+0] = b
		buf[p+1] = g
		buf[p+2] = r
		buf[p+3] = 0xff
	}
}

func DrawRectBorder(buf []byte, stride int, x, y, w, h int, pixel uint32) {
	DrawHLine(buf, stride, x, y, w, pixel)
	DrawHLine(buf, stride, x, y+h-1, w, pixel)
	DrawVLine(buf, stride, x, y, h, pixel)
	DrawVLine(buf, stride, x+w-1, y, h, pixel)
}
