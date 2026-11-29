// Package chalk binds the npm `chalk` package with ANSI SGR styling.
package chalk

import (
	"os"
	"strings"

	"scriptgo/rt"
)

func colorEnabled() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if fc := os.Getenv("FORCE_COLOR"); fc != "" {
		return fc != "0" && strings.ToLower(fc) != "false"
	}
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func wrap(open, close string, args ...rt.Value) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = rt.ToString(a)
	}
	s := strings.Join(parts, " ")
	if s == "" || !colorEnabled() {
		return s
	}
	return "\x1b[" + open + "m" + s + "\x1b[" + close + "m"
}

func Bold(args ...rt.Value) string          { return wrap("1", "22", args...) }
func Dim(args ...rt.Value) string           { return wrap("2", "22", args...) }
func Italic(args ...rt.Value) string        { return wrap("3", "23", args...) }
func Underline(args ...rt.Value) string     { return wrap("4", "24", args...) }
func Inverse(args ...rt.Value) string       { return wrap("7", "27", args...) }
func Strikethrough(args ...rt.Value) string { return wrap("9", "29", args...) }
func Black(args ...rt.Value) string         { return wrap("30", "39", args...) }
func Red(args ...rt.Value) string           { return wrap("31", "39", args...) }
func Green(args ...rt.Value) string         { return wrap("32", "39", args...) }
func Yellow(args ...rt.Value) string        { return wrap("33", "39", args...) }
func Blue(args ...rt.Value) string          { return wrap("34", "39", args...) }
func Magenta(args ...rt.Value) string       { return wrap("35", "39", args...) }
func Cyan(args ...rt.Value) string          { return wrap("36", "39", args...) }
func White(args ...rt.Value) string         { return wrap("37", "39", args...) }
func Gray(args ...rt.Value) string          { return wrap("90", "39", args...) }
func Grey(args ...rt.Value) string          { return wrap("90", "39", args...) }
func Reset(args ...rt.Value) string         { return wrap("0", "0", args...) }

// Default exposes a dynamic chalk object for property/method access.
var Default = func() *rt.Object {
	o := rt.NewObject()
	o.Put("bold", Bold)
	o.Put("dim", Dim)
	o.Put("italic", Italic)
	o.Put("underline", Underline)
	o.Put("inverse", Inverse)
	o.Put("strikethrough", Strikethrough)
	o.Put("black", Black)
	o.Put("red", Red)
	o.Put("green", Green)
	o.Put("yellow", Yellow)
	o.Put("blue", Blue)
	o.Put("magenta", Magenta)
	o.Put("cyan", Cyan)
	o.Put("white", White)
	o.Put("gray", Gray)
	o.Put("grey", Grey)
	o.Put("reset", Reset)
	return o
}()
