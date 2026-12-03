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

// Chalk is a configurable chalk instance (`new Chalk({ level })`).
type Chalk struct {
	Level int
}

// NewChalk constructs a Chalk instance with optional `{ level: 0..3 }`.
func NewChalk(opts ...rt.Value) *Chalk {
	level := 0
	if colorEnabled() {
		level = 3
	}
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if lv := rt.GetProp(opts[0], "level"); !rt.IsNullish(lv) {
			level = int(rt.ToNumber(lv))
		}
	}
	return &Chalk{Level: level}
}

func (c *Chalk) wrap(open, close string, args ...rt.Value) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = rt.ToString(a)
	}
	s := strings.Join(parts, " ")
	if s == "" || c == nil || c.Level <= 0 {
		return s
	}
	return "\x1b[" + open + "m" + s + "\x1b[" + close + "m"
}

func (c *Chalk) Bold(args ...rt.Value) string          { return c.wrap("1", "22", args...) }
func (c *Chalk) Dim(args ...rt.Value) string           { return c.wrap("2", "22", args...) }
func (c *Chalk) Italic(args ...rt.Value) string        { return c.wrap("3", "23", args...) }
func (c *Chalk) Underline(args ...rt.Value) string     { return c.wrap("4", "24", args...) }
func (c *Chalk) Inverse(args ...rt.Value) string       { return c.wrap("7", "27", args...) }
func (c *Chalk) Strikethrough(args ...rt.Value) string { return c.wrap("9", "29", args...) }
func (c *Chalk) Black(args ...rt.Value) string         { return c.wrap("30", "39", args...) }
func (c *Chalk) Red(args ...rt.Value) string           { return c.wrap("31", "39", args...) }
func (c *Chalk) Green(args ...rt.Value) string         { return c.wrap("32", "39", args...) }
func (c *Chalk) Yellow(args ...rt.Value) string        { return c.wrap("33", "39", args...) }
func (c *Chalk) Blue(args ...rt.Value) string          { return c.wrap("34", "39", args...) }
func (c *Chalk) Magenta(args ...rt.Value) string       { return c.wrap("35", "39", args...) }
func (c *Chalk) Cyan(args ...rt.Value) string          { return c.wrap("36", "39", args...) }
func (c *Chalk) White(args ...rt.Value) string         { return c.wrap("37", "39", args...) }
func (c *Chalk) Gray(args ...rt.Value) string          { return c.wrap("90", "39", args...) }
func (c *Chalk) Grey(args ...rt.Value) string          { return c.wrap("90", "39", args...) }
func (c *Chalk) Reset(args ...rt.Value) string         { return c.wrap("0", "0", args...) }

func (c *Chalk) GetField(name string) (rt.Value, bool) {
	switch name {
	case "level":
		return float64(c.Level), true
	case "bold":
		return c.Bold, true
	case "dim":
		return c.Dim, true
	case "italic":
		return c.Italic, true
	case "underline":
		return c.Underline, true
	case "inverse":
		return c.Inverse, true
	case "strikethrough":
		return c.Strikethrough, true
	case "black":
		return c.Black, true
	case "red":
		return c.Red, true
	case "green":
		return c.Green, true
	case "yellow":
		return c.Yellow, true
	case "blue":
		return c.Blue, true
	case "magenta":
		return c.Magenta, true
	case "cyan":
		return c.Cyan, true
	case "white":
		return c.White, true
	case "gray":
		return c.Gray, true
	case "grey":
		return c.Grey, true
	case "reset":
		return c.Reset, true
	}
	return nil, false
}

func (c *Chalk) SetField(name string, v rt.Value) bool {
	if name == "level" {
		c.Level = int(rt.ToNumber(v))
		return true
	}
	return false
}

func (c *Chalk) HasMethod(name string) bool {
	_, ok := c.GetField(name)
	return ok && name != "level"
}

func (c *Chalk) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	fn, ok := c.GetField(name)
	if !ok || name == "level" {
		return nil, false
	}
	return rt.CallDynamic(fn, args...), true
}
