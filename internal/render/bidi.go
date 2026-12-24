package render

import "unicode"

// isInvisibleFormat reports runes that must never reach the bidi algorithm or
// the shaper: embedding/override/isolate controls and other invisible format
// characters. The paste sanitizer strips the same set; output from a program
// (a file being catted, a log line) bypasses paste, so rendering neutralizes
// them too. They are drawn as a visible replacement character in the grid,
// which keeps the column accounting honest and makes a Trojan-Source style
// reordering attempt visible instead of silent.
//
// ZWNJ (U+200C) and ZWJ (U+200D) are deliberately not in this set: they are
// ordinary Persian orthography and emoji glue, and neither can reorder text.
func isInvisibleFormat(r rune) bool {
	switch r {
	case '\u00ad', // soft hyphen
		'\u034f',                                         // combining grapheme joiner
		'\u061c',                                         // arabic letter mark
		'\u180e',                                         // mongolian vowel separator
		'\u200b',                                         // zero width space
		'\u200e',                                         // left-to-right mark
		'\u200f',                                         // right-to-left mark
		'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', // embeddings and overrides
		'\u2060',                               // word joiner
		'\u2061', '\u2062', '\u2063', '\u2064', // invisible operators
		'\u2066', '\u2067', '\u2068', '\u2069', // isolates
		'\u206a', '\u206b', '\u206c', '\u206d', '\u206e', '\u206f',
		'\ufeff',                     // byte order mark / zero width no-break space
		'\ufff9', '\ufffa', '\ufffb': // interlinear annotation anchors
		return true
	}
	// Arabic format signs (U+0600..U+0605) and end-of-ayah (U+06DD) are
	// format characters despite living in the Arabic block.
	if r >= '\u0600' && r <= '\u0605' {
		return true
	}
	return r == '\u06dd'
}

// neutralizeControls replaces invisible format runes with U+FFFD, preserving
// rune indices so cluster mapping back to grid columns stays exact.
func neutralizeControls(rs []rune) []rune {
	out := rs
	for i, r := range rs {
		if isInvisibleFormat(r) {
			if &out[0] == &rs[0] {
				out = append([]rune(nil), rs...)
			}
			out[i] = unicode.ReplacementChar
		}
	}
	return out
}

// rtlSpan is a half-open range of grid columns drawn as one shaped
// right-to-left run.
type rtlSpan struct{ start, end int }

// embeddable reports whether a non-Arabic cell may sit inside an RTL run
// between two Arabic segments: Latin words, numbers, paths, punctuation and
// spaces. Wide cells, box drawing, emoji and controls break the run, as does
// anything the Arabic face has no glyph for (it would shape as .notdef).
func embeddable(r rune, hasGlyph func(rune) bool) bool {
	if r == ' ' || r == 0 {
		return true
	}
	if isInvisibleFormat(r) || arabicRune(r) {
		return false
	}
	if r < 0x20 || r == 0x7f {
		return false
	}
	// Box/block/braille and other terminal art keep their own cells.
	if r >= 0x2500 && r <= 0x25ff {
		return false
	}
	if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsPunct(r) &&
		!unicode.IsSymbol(r) && !unicode.IsMark(r) {
		return false
	}
	// CJK, emoji and other wide scripts are not embedded in an RTL run.
	if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
		return false
	}
	return hasGlyph == nil || hasGlyph(r)
}

// trailingAttach reports runes that belong to the Arabic text before them:
// sentence punctuation, closing brackets, digits and currency amounts, so
// "سلام!" and "قیمت $45" keep the punctuation/amount on the visual left of
// the run instead of stranded to its right. Latin letters are excluded on
// purpose: a trailing English word keeps ordinary left-to-right shell order.
func trailingAttach(r rune) bool {
	if unicode.IsDigit(r) {
		return true
	}
	switch r {
	case '!', '?', '.', ',', ':', ';', ')', ']', '}', '>', '»', '"', '\'',
		'$', '€', '£', '¥', '%', '+', '-', '/', '\\', '=', '*', '#', '@',
		'…', '،', '؛', '؟':
		return true
	}
	return false
}

// leadingAttach reports runes that belong to the Arabic text after them when
// directly adjacent: opening brackets and quotes, so "(سلام)" mirrors
// correctly instead of leaving "(" on the wrong side.
func leadingAttach(r rune) bool {
	switch r {
	case '(', '[', '{', '<', '«', '"', '\'':
		return true
	}
	return false
}

// rtlSpans finds the shaped RTL runs in one row of base runes (0 for empty).
// A run covers Arabic segments plus everything embeddable between them, so
// "فایل config.go رو باز کن" is one run and the embedded file name lands in
// its correct visual place, plus attached leading/trailing neutrals.
func rtlSpans(rs []rune, hasGlyph func(rune) bool) []rtlSpan {
	var spans []rtlSpan
	for i := 0; i < len(rs); {
		if !arabicRune(rs[i]) || isInvisibleFormat(rs[i]) {
			i++
			continue
		}
		start, end := i, i+1
		// Extend over Arabic and embeddable gaps, remembering the last
		// Arabic cell so a trailing Latin word is not swallowed.
		lastArabic := i
		for j := i + 1; j < len(rs); j++ {
			if arabicRune(rs[j]) && !isInvisibleFormat(rs[j]) {
				lastArabic = j
				continue
			}
			if embeddable(rs[j], hasGlyph) {
				continue
			}
			break
		}
		end = lastArabic + 1
		// Trailing neutrals: optional spaces then an attach sequence that
		// contains no letters, e.g. " $45", "!", " 123.45", ")".
		j := end
		for j < len(rs) && rs[j] == ' ' {
			j++
		}
		if j < len(rs) && trailingAttach(rs[j]) {
			k := j
			for k < len(rs) {
				for k < len(rs) && trailingAttach(rs[k]) {
					k++
				}
				// Another attach group after spaces ("» 123.45") belongs
				// to the run too; a Latin word after the spaces does not.
				m := k
				for m < len(rs) && rs[m] == ' ' {
					m++
				}
				if m > k && m < len(rs) && trailingAttach(rs[m]) {
					k = m
					continue
				}
				break
			}
			// Do not swallow a lone separator that introduces following
			// Latin text ("سلام: hello"): a single ':'/','/'-' etc. with
			// a letter after it belongs to the left-to-right text. Digits,
			// currency and sentence punctuation stay attached.
			attach := rs[j:k]
			singleSep := len(attach) == 1 && !unicode.IsDigit(attach[0]) &&
				attach[0] != '!' && attach[0] != '?' && attach[0] != '.' &&
				attach[0] != ')' && attach[0] != ']' && attach[0] != '}' &&
				attach[0] != '»' && attach[0] != '؟' && attach[0] != '،' && attach[0] != '؛'
			next := k
			for next < len(rs) && rs[next] == ' ' {
				next++
			}
			if !(singleSep && next < len(rs) && unicode.IsLetter(rs[next]) && !arabicRune(rs[next])) {
				end = k
			}
		}
		// Leading neutrals directly before the run.
		for start > 0 && leadingAttach(rs[start-1]) {
			start--
		}
		// A currency amount directly before the run ("$45 تومان") is read
		// first, so it belongs at the visual right of the run.
		if start >= 2 {
			j := start
			if rs[j-1] == ' ' {
				j--
			}
			k := j
			for k > 0 && (unicode.IsDigit(rs[k-1]) || rs[k-1] == '.' || rs[k-1] == ',') {
				k--
			}
			if k < j && k > 0 && (rs[k-1] == '$' || rs[k-1] == '€' || rs[k-1] == '£' || rs[k-1] == '¥') {
				start = k - 1
			}
		}
		if n := len(spans); n > 0 && start < spans[n-1].end {
			start = spans[n-1].end
		}
		if start < end {
			spans = append(spans, rtlSpan{start, end})
		}
		i = end
	}
	return spans
}

// visualOrder returns the logical rune indices of text in visual
// left-to-right order under the same bidi rules used for shaping, with
// invisible format controls neutralized first. It exists so the mapping can
// be tested and reasoned about without a font.
func visualOrder(text string) []int {
	rs := neutralizeControls([]rune(text))
	order, err := bidiOrder(rs)
	if err != nil {
		out := make([]int, len(rs))
		for i := range out {
			out[i] = i
		}
		return out
	}
	return order
}
