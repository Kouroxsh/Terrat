package assets

import _ "embed"

//go:embed icon.png
var IconPNG []byte

// ArabicFontTTF is IBM Plex Sans Arabic Medium (SIL Open Font License 1.1,
// see fonts/IBMPlexSansArabic-LICENSE.txt). It covers Arabic and Persian and
// is bundled so shaping works on systems without a suitable font installed.
//
//go:embed fonts/IBMPlexSansArabic-Medium.ttf
var ArabicFontTTF []byte
