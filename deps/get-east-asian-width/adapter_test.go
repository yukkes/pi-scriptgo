package geteastasianwidth

import "testing"

func TestEastAsianWidth(t *testing.T) {
	cases := []struct {
		cp   float64
		want float64
	}{
		{'A', 1},
		{'あ', 2},
		{'漢', 2},
		{0x1F600, 2}, // 😀
		{0xFF61, 1},  // halfwidth katakana
	}
	for _, tc := range cases {
		if got := EastAsianWidth(tc.cp); got != tc.want {
			t.Errorf("EastAsianWidth(U+%04X) = %v, want %v", int(tc.cp), got, tc.want)
		}
	}
}
