// Package marked binds npm package "marked" (18.0.11) to PiG's pure-Go
// marked 18.0.11 + marked-cjk-friendly 0.1.2 lexer.
package marked

import (
	"sort"
	"strings"
	"unicode"

	"pi-scriptgo/deps/pig/widthx"
	"scriptgo/rt"
)

func autocompleteSeparator(r rune) bool {
	return widthx.IsJSSpace(r) || strings.ContainsRune("，．：；！？（）［］｛｝“”‘’…—", r) || (unicode.IsPunct(r) && widthx.IsCJKBreak(string(r)))
}

// InlineLexer exposes inlineTokens for custom Tokenizer subclasses.
type InlineLexer struct {
	state *markedInlineState
}

func (l *InlineLexer) InlineTokens(src string) *rt.Array[rt.Value] {
	st := l.state
	if st == nil {
		st = &markedInlineState{}
		st.startDocument()
	}
	return inlineTokensToJS(lexMarkedInline(src, st))
}

// Tokenizer is marked's base Tokenizer class (subclassed by MarkdownTokenizer).
type Tokenizer struct {
	Lexer *InlineLexer
}

func NewTokenizer(_ ...rt.Value) *Tokenizer {
	return &Tokenizer{Lexer: &InlineLexer{}}
}

func (t *Tokenizer) Url(src string) rt.Value {
	st := &markedInlineState{}
	st.startDocument()
	toks := lexMarkedInline(src, st)
	if len(toks) > 0 && toks[0].kind == markedLink {
		return inlineTokenToJS(toks[0])
	}
	return rt.Undefined
}

func (t *Tokenizer) Del(src string) rt.Value {
	st := &markedInlineState{}
	st.startDocument()
	toks := lexMarkedInline(src, st)
	if len(toks) > 0 && toks[0].kind == markedDel {
		return inlineTokenToJS(toks[0])
	}
	return rt.Undefined
}

// Marked is marked's main parser/lexer entry point.
type Marked struct {
	opts []rt.Value
}

func NewMarked(args ...rt.Value) *Marked {
	return &Marked{opts: args}
}

func (m *Marked) SetOptions(opts rt.Value) *Marked {
	m.opts = append(m.opts, opts)
	return m
}

func (m *Marked) Use(args ...rt.Value) *Marked {
	m.opts = append(m.opts, args...)
	return m
}

// Lexer tokenizes markdown source into a marked TokensList (*rt.Array[rt.Value]).
func (m *Marked) Lexer(src string) *rt.Array[rt.Value] {
	state := &markedInlineState{}
	state.startDocument()
	blocks := state.blockLexer().lexRunes(state.blockRunes(src), src)
	if state.relex {
		state.restartWithLinks()
		blocks = state.blockLexer().lexRunes(state.blockRunes(src), src)
	}
	out := make([]rt.Value, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, blockToJS(b, state))
	}
	arr := rt.NewArray(out...)
	// marked's TokensList carries the document's link definitions.
	links := rt.NewObject()
	tags := make([]string, 0, len(state.links))
	for tag := range state.links {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		links.Put(tag, rt.NewObject("href", state.links[tag]))
	}
	rt.SetProp(arr, "links", links)
	return arr
}

func blockToJS(b *markedBlock, state *markedInlineState) rt.Value {
	obj := rt.NewObject("type", b.kind, "raw", b.raw)
	switch b.kind {
	case "heading":
		obj.Put("depth", float64(b.depth))
		obj.Put("text", b.text)
		if b.entry != nil {
			obj.Put("tokens", inlineTokensToJS(lexMarkedInline(b.entry.src, state)))
		} else {
			obj.Put("tokens", rt.NewArray[rt.Value]())
		}
	case "paragraph":
		obj.Put("text", b.text)
		if b.entry != nil {
			obj.Put("tokens", inlineTokensToJS(lexMarkedInline(b.entry.src, state)))
		} else {
			obj.Put("tokens", rt.NewArray[rt.Value]())
		}
	case "text":
		obj.Put("text", b.text)
		if b.entry != nil {
			obj.Put("tokens", inlineTokensToJS(lexMarkedInline(b.entry.src, state)))
		}
	case "code":
		obj.Put("text", b.text)
		obj.Put("lang", b.lang)
	case "blockquote":
		obj.Put("text", b.text)
		children := make([]rt.Value, len(b.tokens))
		for i, c := range b.tokens {
			children[i] = blockToJS(c, state)
		}
		obj.Put("tokens", rt.NewArray(children...))
	case "list":
		obj.Put("ordered", b.ordered)
		obj.Put("start", float64(b.start))
		obj.Put("loose", b.loose)
		items := make([]rt.Value, len(b.items))
		for i, it := range b.items {
			items[i] = listItemToJS(it, state)
		}
		obj.Put("items", rt.NewArray(items...))
	case "table":
		header := make([]rt.Value, len(b.header))
		for i, cell := range b.header {
			header[i] = tableCellToJS(cell, state)
		}
		rows := make([]rt.Value, len(b.rows))
		for i, row := range b.rows {
			cells := make([]rt.Value, len(row))
			for j, cell := range row {
				cells[j] = tableCellToJS(cell, state)
			}
			rows[i] = rt.NewArray(cells...)
		}
		obj.Put("header", rt.NewArray(header...))
		obj.Put("rows", rt.NewArray(rows...))
	case "html":
		obj.Put("text", b.text)
	case "latexBlock":
		obj.Put("text", b.text)
		obj.Put("pending", b.pending)
	case "def":
		obj.Put("tag", b.tag)
	}
	return obj
}

func listItemToJS(it *markedBlock, state *markedInlineState) rt.Value {
	obj := rt.NewObject(
		"type", "list_item",
		"raw", it.raw,
		"text", it.text,
		"task", it.task,
		"checked", it.checked,
		"loose", it.loose,
	)
	children := make([]rt.Value, len(it.tokens))
	for i, c := range it.tokens {
		children[i] = blockToJS(c, state)
	}
	obj.Put("tokens", rt.NewArray(children...))
	return obj
}

func tableCellToJS(cell *markedInlineEntry, state *markedInlineState) rt.Value {
	src := ""
	if cell != nil {
		src = cell.src
	}
	return rt.NewObject(
		"text", src,
		"tokens", inlineTokensToJS(lexMarkedInline(src, state)),
	)
}

func inlineTokensToJS(tokens []markedToken) *rt.Array[rt.Value] {
	out := make([]rt.Value, len(tokens))
	for i, tok := range tokens {
		out[i] = inlineTokenToJS(tok)
	}
	return rt.NewArray(out...)
}

func inlineTokenToJS(tok markedToken) rt.Value {
	switch tok.kind {
	case markedText:
		return rt.NewObject("type", "text", "raw", tok.raw, "text", tok.text)
	case markedEscape:
		return rt.NewObject("type", "escape", "raw", tok.raw, "text", tok.text)
	case markedHTML:
		return rt.NewObject("type", "html", "raw", tok.raw, "text", tok.text)
	case markedCodespan:
		return rt.NewObject("type", "codespan", "raw", tok.raw, "text", tok.text)
	case markedBr:
		return rt.NewObject("type", "br", "raw", tok.raw)
	case markedStrong:
		return rt.NewObject("type", "strong", "raw", tok.raw, "text", tok.text, "tokens", inlineTokensToJS(tok.tokens))
	case markedEm:
		return rt.NewObject("type", "em", "raw", tok.raw, "text", tok.text, "tokens", inlineTokensToJS(tok.tokens))
	case markedDel:
		return rt.NewObject("type", "del", "raw", tok.raw, "text", tok.text, "tokens", inlineTokensToJS(tok.tokens))
	case markedLink:
		return rt.NewObject("type", "link", "raw", tok.raw, "text", tok.text, "href", tok.href, "tokens", inlineTokensToJS(tok.tokens))
	case markedImage:
		return rt.NewObject("type", "image", "raw", tok.raw, "text", tok.text, "href", tok.href)
	case markedLatex:
		if tok.latex != nil {
			return rt.NewObject("type", "latexInline", "raw", tok.latex.raw, "text", tok.latex.text, "pending", tok.latex.pending)
		}
		return rt.NewObject("type", "latexInline", "raw", tok.raw, "text", tok.text)
	}
	return rt.NewObject("type", "text", "raw", tok.raw, "text", tok.text)
}

// Lexer is marked's top-level `lexer(src, options?)` function.
func Lexer(src string, _ ...rt.Value) *rt.Array[rt.Value] {
	return (&Marked{}).Lexer(src)
}

// WalkTokens is marked's top-level `walkTokens(tokens, callback)` function.
func WalkTokens(tokens rt.Value, callback rt.Value) rt.Value {
	walkTokenList(tokens, callback)
	return rt.Undefined
}

func walkTokenList(tokens rt.Value, callback rt.Value) {
	if !rt.IsArray(tokens) {
		return
	}
	n := int(rt.ToNumber(rt.GetProp(tokens, "length")))
	for i := 0; i < n; i++ {
		tok := rt.GetIndex(tokens, float64(i))
		if rt.IsNullish(tok) {
			continue
		}
		rt.CallDynamic(callback, tok)
		switch rt.ToString(rt.GetProp(tok, "type")) {
		case "table":
			if header := rt.GetProp(tok, "header"); rt.IsArray(header) {
				hn := int(rt.ToNumber(rt.GetProp(header, "length")))
				for j := 0; j < hn; j++ {
					cell := rt.GetIndex(header, float64(j))
					walkTokenList(rt.GetProp(cell, "tokens"), callback)
				}
			}
			if rows := rt.GetProp(tok, "rows"); rt.IsArray(rows) {
				rn := int(rt.ToNumber(rt.GetProp(rows, "length")))
				for j := 0; j < rn; j++ {
					row := rt.GetIndex(rows, float64(j))
					if !rt.IsArray(row) {
						continue
					}
					cn := int(rt.ToNumber(rt.GetProp(row, "length")))
					for k := 0; k < cn; k++ {
						cell := rt.GetIndex(row, float64(k))
						walkTokenList(rt.GetProp(cell, "tokens"), callback)
					}
				}
			}
		case "list":
			walkTokenList(rt.GetProp(tok, "items"), callback)
		default:
			if sub := rt.GetProp(tok, "tokens"); rt.IsArray(sub) {
				walkTokenList(sub, callback)
			}
		}
	}
}
