package render

import (
	"unicode"

	"github.com/Kouroxsh/Terrat/internal/terminal"
)

// Grapheme-cluster helpers for the places that measure or draw whole strings
// (tab titles, search bar, diagnostics, ghost text) rather than grid cells.
// The grid itself assigns columns in the terminal package; here a cluster is
// a base rune plus its combining marks, variation selectors, skin-tone
// modifiers and ZWJ-joined emoji, a regional-indicator flag pair, or a
// keycap sequence. Widths follow the usual terminal convention: emoji
// clusters are two cells, combining marks and joiners are zero.

func isRegionalIndicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func isSkinTone(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }

func isVariationSelector(r rune) bool {
	return (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0xe0100 && r <= 0xe01ef)
}

func isTagRune(r rune) bool { return r >= 0xe0020 && r <= 0xe007f }

// isEmojiRune reports runes that commonly have a color emoji presentation.
func isEmojiRune(r rune) bool {
	switch {
	case r >= 0x1f000 && r <= 0x1faff,
		r >= 0x2600 && r <= 0x27bf,
		r == 0x203c, r == 0x2049, r == 0x2122, r == 0x2139,
		r >= 0x2194 && r <= 0x21aa,
		r >= 0x231a && r <= 0x23fa,
		r >= 0x25aa && r <= 0x25fe,
		r >= 0x2934 && r <= 0x2935,
		r >= 0x2b00 && r <= 0x2bff,
		r == 0x3030, r == 0x303d, r == 0x3297, r == 0x3299:
		return true
	}
	return false
}

// graphemeClusters splits s into clusters as described above. It is not a
// full UAX #29 segmenter (Indic conjuncts and Hangul jamo sequences are
// approximated by combining-mark attachment), which is enough for measuring
// and drawing UI strings without splitting an emoji or an accent.
func graphemeClusters(s string) []string {
	rs := []rune(s)
	var out []string
	for i := 0; i < len(rs); {
		start := i
		i++
		// Flag: exactly two regional indicators.
		if isRegionalIndicator(rs[start]) && i < len(rs) && isRegionalIndicator(rs[i]) {
			i++
		}
		for i < len(rs) {
			r := rs[i]
			switch {
			case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r):
				i++
			case isVariationSelector(r) || isSkinTone(r) || isTagRune(r):
				i++
			case r == '\u200c': // ZWNJ stays with the preceding cluster
				i++
			case r == '\u200d' && i+1 < len(rs): // ZWJ joins the next base
				i += 2
				if isRegionalIndicator(rs[i-1]) && i < len(rs) && isRegionalIndicator(rs[i]) {
					i++
				}
			default:
				goto done
			}
		}
	done:
		out = append(out, string(rs[start:i]))
	}
	return out
}

// clusterWidth is the cell width of one grapheme cluster in UI text.
func clusterWidth(cluster string) int {
	rs := []rune(cluster)
	if len(rs) == 0 {
		return 0
	}
	if isInvisibleFormat(rs[0]) {
		return 1 // drawn as a visible replacement
	}
	// Keycap and emoji-presentation sequences are two cells in UI text,
	// even though the grid may have given the base a single column.
	for _, r := range rs[1:] {
		if r == '\u20e3' {
			return 2
		}
		if r == '\ufe0f' && isEmojiRune(rs[0]) {
			return 2
		}
	}
	if isRegionalIndicator(rs[0]) {
		return 2
	}
	// A ZWJ sequence renders as the single joined emoji.
	w := terminal.RuneWidth(rs[0])
	if w == 0 && len(rs) > 1 {
		// Standalone mark with a following base via ZWJ, or similar.
		for _, r := range rs[1:] {
			if terminal.RuneWidth(r) > w {
				w = terminal.RuneWidth(r)
			}
		}
	}
	return w
}

// displayWidth measures s in terminal cells, grapheme cluster by cluster.
func displayWidth(s string) int {
	w := 0
	for _, c := range graphemeClusters(s) {
		w += clusterWidth(c)
	}
	return w
}

// truncateString shortens s to at most maxCells cells, ending with ellipsis
// when it had to cut. Clusters are never split.
func truncateString(s string, maxCells int, ellipsis string) string {
	if maxCells <= 0 {
		return ""
	}
	if displayWidth(s) <= maxCells {
		return s
	}
	ew := displayWidth(ellipsis)
	if maxCells <= ew {
		ellipsis, ew = "", 0
	}
	out := ""
	w := 0
	for _, c := range graphemeClusters(s) {
		cw := clusterWidth(c)
		if w+cw > maxCells-ew {
			break
		}
		out += c
		w += cw
	}
	return out + ellipsis
}

// truncateQueryEnd keeps the last maxCells cells of q, cluster-safe, for the
// search bar where the end of the query is what matters.
func truncateQueryEnd(q string, maxCells int) string {
	if maxCells <= 0 {
		return ""
	}
	if displayWidth(q) <= maxCells {
		return q
	}
	clusters := graphemeClusters(q)
	out := ""
	w := 0
	for i := len(clusters) - 1; i >= 0; i-- {
		cw := clusterWidth(clusters[i])
		if w+cw > maxCells {
			break
		}
		out = clusters[i] + out
		w += cw
	}
	return out
}
