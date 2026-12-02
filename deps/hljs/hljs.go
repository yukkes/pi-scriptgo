// Package hljs binds `highlight.js/lib/core.js`, `highlight.js/lib/index.js`
// and `highlight.js/lib/languages/*.js` (highlight.js 10.7.3) to PiG's Go port
// of highlight.js (deps/pig/hljs): the same engine over the grammar objects
// highlight.js builds, snapshotted from this Pi release
// (scripts/gen-hljs-grammars.mjs), so the HTML is highlight.js's.
package hljs

import (
	"sync"

	"pi-scriptgo/deps/jsconv"
	pighljs "pi-scriptgo/deps/pig/hljs"
	"scriptgo/rt"
)

// registry is the highlight.js instance. It starts with the languages Pi's
// syntax-highlight module registers when it loads.
var registry = sync.OnceValue(pighljs.NewRegistry)

func init() {
	// Pi's loadAllHighlightLanguages imports highlight.js/lib/index.js, which
	// registers every language highlight.js has.
	rt.RegisterBuiltinModule("highlight.js/lib/index.js", func() rt.Value {
		registry().LoadAllLanguages()
		return rt.NewObject()
	})
}

// Default is a language module's default export (its definition function).
var Default rt.Value = func(_ ...rt.Value) rt.Value { return rt.NewObject() }

// RegisterLanguage is `hljs.registerLanguage(name, language)`. The grammar
// snapshot already holds the languages Pi registers, in Pi's order.
func RegisterLanguage(name string, _ ...rt.Value) {}

// GetLanguage is `hljs.getLanguage(name)`: undefined for an unknown language.
func GetLanguage(name string) rt.Value {
	if !registry().SupportsLanguage(name) {
		return rt.Undefined
	}
	return rt.NewObject("name", name)
}

// ListLanguages is `hljs.listLanguages()`.
func ListLanguages() *rt.Array[string] {
	return rt.FromSlice(registry().Languages())
}

func result(html string, err error, language string) *rt.Object {
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	return rt.NewObject("value", html, "language", language)
}

// Highlight is `hljs.highlight(code, { language, ignoreIllegals })`.
func Highlight(code string, opts ...rt.Value) *rt.Object {
	language, ignoreIllegals := "", false
	if len(opts) > 0 {
		language = jsconv.StringProp(opts[0], "language", "")
		ignoreIllegals = rt.Truthy(rt.GetProp(opts[0], "ignoreIllegals"))
	}
	html, err := registry().Highlight(code, language, ignoreIllegals)
	return result(html, err, language)
}

// HighlightAuto is `hljs.highlightAuto(code, languageSubset?)`.
func HighlightAuto(code string, subset ...rt.Value) *rt.Object {
	var languages []string
	if len(subset) > 0 && !rt.IsNullish(subset[0]) {
		for _, v := range rt.IterValues(subset[0]) {
			languages = append(languages, rt.ToString(v))
		}
	}
	html, err := registry().HighlightAuto(code, languages)
	return result(html, err, "")
}
