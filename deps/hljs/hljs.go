// Package hljs binds `highlight.js/lib/core.js`, `highlight.js/lib/index.js`,
// and `highlight.js/lib/languages/*.js` to github.com/alecthomas/chroma/v2
// (the same syntax highlighter library PiG uses).
package hljs

import (
	"html"
	"sort"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

var (
	regMu      sync.RWMutex
	registered = map[string]bool{}
)

// Default is used when `highlight.js/lib/languages/*.js` or `highlight.js/lib/index.js` is imported.
var Default rt.Value = func(_ ...rt.Value) rt.Value { return rt.NewObject() }

// RegisterLanguage implements `hljs.registerLanguage(name, langFn)`.
func RegisterLanguage(name string, _ ...rt.Value) {
	regMu.Lock()
	registered[strings.ToLower(name)] = true
	regMu.Unlock()
}

func resolveLexer(name string) chroma.Lexer {
	if name == "" {
		return nil
	}
	return lexers.Get(name)
}

// GetLanguage implements `hljs.getLanguage(name)`.
func GetLanguage(name string) rt.Value {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return rt.Undefined
	}
	if resolveLexer(low) != nil {
		obj := rt.NewObject()
		obj.Put("name", low)
		return obj
	}
	regMu.RLock()
	ok := registered[low]
	regMu.RUnlock()
	if ok {
		obj := rt.NewObject()
		obj.Put("name", low)
		return obj
	}
	return rt.Undefined
}

// ListLanguages implements `hljs.listLanguages()`.
func ListLanguages() *rt.Array[string] {
	seen := map[string]bool{}
	for _, n := range lexers.Names(false) {
		seen[strings.ToLower(n)] = true
	}
	regMu.RLock()
	for n := range registered {
		seen[n] = true
	}
	regMu.RUnlock()
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return rt.FromSlice(names)
}

func tokenTypeToHLJS(t chroma.TokenType) string {
	switch t {
	case chroma.Keyword, chroma.KeywordDeclaration, chroma.KeywordNamespace, chroma.KeywordPseudo, chroma.KeywordReserved:
		return "keyword"
	case chroma.KeywordConstant:
		return "literal"
	case chroma.KeywordType:
		return "type"
	case chroma.NameBuiltin, chroma.NameBuiltinPseudo:
		return "built_in"
	case chroma.NameClass:
		return "title class_"
	case chroma.NameFunction, chroma.NameFunctionMagic:
		return "title function_"
	case chroma.NameDecorator:
		return "meta"
	case chroma.NameAttribute:
		return "attr"
	case chroma.NameTag:
		return "name"
	case chroma.NameVariable, chroma.NameVariableClass, chroma.NameVariableGlobal, chroma.NameVariableInstance:
		return "variable"
	case chroma.NameConstant:
		return "variable constant_"
	case chroma.NameProperty:
		return "property"
	case chroma.LiteralString, chroma.LiteralStringDouble, chroma.LiteralStringSingle,
		chroma.LiteralStringBacktick, chroma.LiteralStringChar, chroma.LiteralStringDoc,
		chroma.LiteralStringHeredoc, chroma.LiteralStringInterpol, chroma.LiteralStringOther,
		chroma.LiteralStringAffix, chroma.LiteralStringDelimiter:
		return "string"
	case chroma.LiteralStringEscape:
		return "subst"
	case chroma.LiteralStringRegex:
		return "regexp"
	case chroma.LiteralStringSymbol:
		return "symbol"
	case chroma.LiteralNumber, chroma.LiteralNumberBin, chroma.LiteralNumberFloat,
		chroma.LiteralNumberHex, chroma.LiteralNumberInteger, chroma.LiteralNumberIntegerLong,
		chroma.LiteralNumberOct:
		return "number"
	case chroma.Comment, chroma.CommentHashbang, chroma.CommentMultiline,
		chroma.CommentSingle, chroma.CommentSpecial:
		return "comment"
	case chroma.CommentPreproc, chroma.CommentPreprocFile:
		return "meta"
	case chroma.Operator, chroma.OperatorWord:
		return "operator"
	case chroma.Punctuation:
		return "punctuation"
	case chroma.GenericDeleted:
		return "deletion"
	case chroma.GenericInserted:
		return "addition"
	case chroma.GenericHeading, chroma.GenericSubheading:
		return "section"
	case chroma.GenericStrong:
		return "strong"
	case chroma.GenericEmph:
		return "emphasis"
	default:
		if t.InCategory(chroma.Keyword) {
			return "keyword"
		}
		if t.InCategory(chroma.Comment) {
			return "comment"
		}
		if t.InCategory(chroma.LiteralString) {
			return "string"
		}
		if t.InCategory(chroma.LiteralNumber) {
			return "number"
		}
		return ""
	}
}

func highlightWithLexer(code string, lexer chroma.Lexer) string {
	if lexer == nil {
		return html.EscapeString(code)
	}
	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return html.EscapeString(code)
	}
	var b strings.Builder
	for _, tok := range it.Tokens() {
		escaped := html.EscapeString(tok.Value)
		if cls := tokenTypeToHLJS(tok.Type); cls != "" {
			b.WriteString(`<span class="hljs-`)
			b.WriteString(cls)
			b.WriteString(`">`)
			b.WriteString(escaped)
			b.WriteString(`</span>`)
		} else {
			b.WriteString(escaped)
		}
	}
	return b.String()
}

// Highlight implements `hljs.highlight(code, { language, ignoreIllegals })`.
func Highlight(code string, opts ...rt.Value) *rt.Object {
	lang := ""
	if len(opts) > 0 {
		lang = jsconv.StringProp(opts[0], "language", "")
	}
	val := highlightWithLexer(code, resolveLexer(lang))
	res := rt.NewObject()
	res.Put("value", val)
	res.Put("language", lang)
	return res
}

// HighlightAuto implements `hljs.highlightAuto(code, languageSubset?)`.
func HighlightAuto(code string, _ ...rt.Value) *rt.Object {
	lexer := lexers.Analyse(code)
	lang := ""
	if lexer != nil && lexer.Config() != nil {
		lang = strings.ToLower(lexer.Config().Name)
	}
	res := rt.NewObject()
	res.Put("value", highlightWithLexer(code, lexer))
	res.Put("language", lang)
	return res
}
