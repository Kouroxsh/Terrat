package app

import "testing"

func TestGhostTextSuppressesArabicUntilItCanBeShaped(t *testing.T) {
	for _, tc := range []struct{ input, suffix, want string }{
		{"ا", "ین یک پیشنهاد فارسی است", ""},
		{"cat ", "فایل.txt", ""},
		{"می‌", "نویسم", ""},
		{"git", " status", " status"},
	} {
		if got := visibleGhostText(tc.input, tc.suffix); got != tc.want {
			t.Errorf("input %q suffix %q: got %q, want %q", tc.input, tc.suffix, got, tc.want)
		}
	}
}
