// Package geteastasianwidth binds npm package "get-east-asian-width" (1.6.0)
// to PiG's widthx.EastAsianWidth Unicode table implementation.
package geteastasianwidth

import (
	"pi-scriptgo/deps/pig/widthx"
	"scriptgo/rt"
)

func EastAsianWidth(codePoint float64, _ ...rt.Value) float64 {
	return float64(widthx.EastAsianWidth(rune(codePoint)))
}
