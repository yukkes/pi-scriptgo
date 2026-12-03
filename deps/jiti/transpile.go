package jiti

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// transpile converts a TypeScript or JavaScript module into CommonJS JavaScript
// that goja executes directly, replacing esbuild:
//   - strips TypeScript types, interfaces, type aliases, ambient declarations,
//     type assertions (`as`, `satisfies`, `!`), generics, and class modifiers
//   - lowers TypeScript `enum` and constructor parameter properties
//   - converts ESM `import` / `export` statements to CommonJS
//   - lowers `for await (... of ...)` loops for goja
//   - rewrites `import.meta.{url,filename,dirname}`, `import(...)`, and
//     free `globalThis` / `global` references.
func transpile(file, src string) string {
	ext := strings.ToLower(filepath.Ext(file))
	isTS := ext == ".ts" || ext == ".mts" || ext == ".cts" || ext == ".tsx"
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	p := &transpiler{
		file:    file,
		dir:     filepath.Dir(file),
		fileURL: fileURL,
		isTS:    isTS,
		toks:    lexTS(src),
	}
	return p.run()
}

// ---- Lexer -----------------------------------------------------------------

type tKind int

const (
	tkEOF tKind = iota
	tkIdent
	tkNumber
	tkString
	tkTemplate // complete `...` or head `...${ or mid }...${ or tail }...`
	tkRegex
	tkPunct
)

type token struct {
	kind       tKind
	val        string
	nlBefore   bool // true if a newline appeared before this token
	newlines   int  // number of newlines in skipped trivia before this token
	tplHead    bool // `...${
	tplMid     bool // }...${
	tplTail    bool // }...`
	tplFull    bool // `...`
	condClose  bool // ')' that closes if/while/for/with condition
}

func lexTS(src string) []token {
	// Strip UTF-8 BOM and leading shebang.
	src = strings.TrimPrefix(src, "\uFEFF")
	i := 0
	n := len(src)
	newlines := 0
	if strings.HasPrefix(src, "#!") {
		for i < n && src[i] != '\n' {
			i++
		}
		if i < n {
			i++
			newlines++
		}
	}

	var toks []token
	// Track template literal `${...}` brace nesting.
	var tplBraces []int
	// Track parens opened after if/while/for/with so we know when ')' ends a
	// control condition (where a regex or unary '!' starts a statement).
	type parenEntry struct{ isCond bool }
	var parens []parenEntry

	prevIsValue := func() bool {
		if len(toks) == 0 {
			return false
		}
		last := toks[len(toks)-1]
		switch last.kind {
		case tkNumber, tkString, tkRegex:
			return true
		case tkTemplate:
			return last.tplFull || last.tplTail
		case tkIdent:
			switch last.val {
			case "return", "throw", "case", "in", "of", "instanceof", "typeof",
				"void", "delete", "await", "yield", "new", "else", "do",
				"extends", "implements", "export", "default", "import", "from",
				"const", "let", "var", "function", "class", "async", "static",
				"get", "set", "type", "interface", "enum", "declare", "as", "satisfies":
				return false
			}
			return true
		case tkPunct:
			switch last.val {
			case ")":
				return !last.condClose
			case "]", "++", "--":
				return true
			case "}":
				// Block end vs object/function expression: conservatively allow regex
				// after statement-level '}', handled via canRegex below.
				return false
			}
		}
		return false
	}

	emit := func(t token) {
		t.nlBefore = newlines > 0
		t.newlines = newlines
		newlines = 0
		toks = append(toks, t)
	}

	scanTpl := func(start int, isResume bool) int {
		j := start
		for j < n {
			c := src[j]
			if c == '\\' && j+1 < n {
				j += 2
				continue
			}
			if c == '`' {
				j++
				tok := token{kind: tkTemplate, val: src[start-1 : j]}
				if isResume {
					tok.tplTail = true
				} else {
					tok.tplFull = true
				}
				emit(tok)
				return j
			}
			if c == '$' && j+1 < n && src[j+1] == '{' {
				j += 2
				tok := token{kind: tkTemplate, val: src[start-1 : j]}
				if isResume {
					tok.tplMid = true
				} else {
					tok.tplHead = true
				}
				emit(tok)
				tplBraces = append(tplBraces, 0)
				return j
			}
			j++
		}
		tok := token{kind: tkTemplate, val: src[start-1 : j]}
		if isResume {
			tok.tplTail = true
		} else {
			tok.tplFull = true
		}
		emit(tok)
		return j
	}

	for i < n {
		c := src[i]
		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if c == '\n' {
			newlines++
			i++
			continue
		}
		// Line comment
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					newlines++
				}
				i++
			}
			if i+1 < n {
				i += 2
			}
			continue
		}
		// String literal
		if c == '\'' || c == '"' {
			start := i
			q := c
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == q {
					i++
					break
				}
				i++
			}
			emit(token{kind: tkString, val: src[start:i]})
			continue
		}
		// Template literal
		if c == '`' {
			i = scanTpl(i+1, false)
			continue
		}
		// Braces inside template literal `${...}`
		if len(tplBraces) > 0 && (c == '{' || c == '}') {
			if c == '{' {
				tplBraces[len(tplBraces)-1]++
				emit(token{kind: tkPunct, val: "{"})
				i++
				continue
			}
			if tplBraces[len(tplBraces)-1] == 0 {
				tplBraces = tplBraces[:len(tplBraces)-1]
				i = scanTpl(i+1, true)
				continue
			}
			tplBraces[len(tplBraces)-1]--
			emit(token{kind: tkPunct, val: "}"})
			i++
			continue
		}
		// Regex literal vs division `/` / `/=`
		if c == '/' && !prevIsValue() {
			start := i
			i++
			inClass := false
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					i += 2
					continue
				}
				if ch == '[' {
					inClass = true
				} else if ch == ']' {
					inClass = false
				} else if ch == '/' && !inClass {
					i++
					for i < n && isTSIdentPart(src[i]) {
						i++
					}
					closed = true
					break
				} else if ch == '\n' {
					break
				}
				i++
			}
			if closed {
				emit(token{kind: tkRegex, val: src[start:i]})
				continue
			}
			// Fallback: not a regex, rewind to `/`
			i = start
		}
		// Numbers
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			if c == '0' && i+1 < n && (src[i+1] == 'x' || src[i+1] == 'X' || src[i+1] == 'b' || src[i+1] == 'B' || src[i+1] == 'o' || src[i+1] == 'O') {
				i += 2
				for i < n && (isTSIdentPart(src[i]) || src[i] == '_') {
					i++
				}
			} else {
				for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
					i++
				}
				if i < n && src[i] == '.' {
					i++
					for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
						i++
					}
				}
				if i < n && (src[i] == 'e' || src[i] == 'E') {
					i++
					if i < n && (src[i] == '+' || src[i] == '-') {
						i++
					}
					for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
						i++
					}
				}
				if i < n && src[i] == 'n' {
					i++
				}
			}
			emit(token{kind: tkNumber, val: src[start:i]})
			continue
		}
		// Private identifier `#foo` or normal identifier
		if c == '#' && i+1 < n && isTSIdentStart(src[i+1]) {
			start := i
			i++
			for i < n && isTSIdentPart(src[i]) {
				i++
			}
			emit(token{kind: tkIdent, val: src[start:i]})
			continue
		}
		if isTSIdentStart(c) {
			start := i
			i++
			for i < n && isTSIdentPart(src[i]) {
				i++
			}
			emit(token{kind: tkIdent, val: src[start:i]})
			continue
		}
		// Punctuation / multi-char operators
		// Note: `>=`, `>>`, `>>>` are handled carefully; keep `>` single inside
		// nested generic type args (`Map<string, Array<number>>`) by NOT fusing `>>`
		// unless followed by `=` or kept as `>` + `>`? Wait: JS needs `>>` / `>>>`
		// as operators, and `skipAngleTypeArgs` can split `>>` / `>>>` cleanly!
		op := scanPunct(src, i)
		i += len(op)
		t := token{kind: tkPunct, val: op}
		if op == "(" {
			isCond := false
			if len(toks) > 0 && toks[len(toks)-1].kind == tkIdent {
				switch toks[len(toks)-1].val {
				case "if", "while", "for", "with":
					isCond = true
				case "await":
					// `for await (`
					if len(toks) >= 2 && toks[len(toks)-2].kind == tkIdent && toks[len(toks)-2].val == "for" {
						isCond = true
					}
				}
			}
			parens = append(parens, parenEntry{isCond: isCond})
		} else if op == ")" && len(parens) > 0 {
			t.condClose = parens[len(parens)-1].isCond
			parens = parens[:len(parens)-1]
		}
		emit(t)
	}
	emit(token{kind: tkEOF})
	return toks
}

func isTSIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$' || c >= 0x80
}

func isTSIdentPart(c byte) bool {
	return isTSIdentStart(c) || (c >= '0' && c <= '9')
}

func scanPunct(s string, i int) string {
	rem := s[i:]
	for _, op := range []string{
		">>>=",
		"===", "!==", ">>>", "<<=", ">>=", "**=", "&&=", "||=", "??=", "...",
		"==", "!=", "<=", ">=", "=>", "++", "--", "&&", "||", "??", "**",
		"<<", ">>", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
	} {
		if strings.HasPrefix(rem, op) {
			return op
		}
	}
	// `?.` is only optional chaining when NOT followed by a digit (`a ? .5 : 1`).
	if strings.HasPrefix(rem, "?.") && (len(rem) < 3 || rem[2] < '0' || rem[2] > '9') {
		return "?."
	}
	return rem[:1]
}

// ---- Transpiler ------------------------------------------------------------

type transpiler struct {
	file, dir, fileURL string
	isTS               bool
	toks               []token
	out                strings.Builder
	tmpSeq             int
	hasESMExport       bool
	inAsyncGen         bool
	liveExports        []exportBinding // emitted with getter at end/hoisted
}

type exportBinding struct {
	exportName string
	localName  string
}

func (p *transpiler) fresh(prefix string) string {
	p.tmpSeq++
	return fmt.Sprintf("__pi_%s%d", prefix, p.tmpSeq)
}

func (p *transpiler) at(i int) token {
	if i < 0 || i >= len(p.toks) {
		return token{kind: tkEOF}
	}
	return p.toks[i]
}

func (p *transpiler) writeNL(count int) {
	for range count {
		p.out.WriteByte('\n')
	}
}

// writeSkippedNewlines preserves line count when skipping a range of tokens.
func (p *transpiler) writeSkippedNewlines(from, to int) {
	for k := from; k < to && k < len(p.toks); k++ {
		p.writeNL(p.toks[k].newlines)
	}
}

func (p *transpiler) writeSep(tok token) {
	if tok.newlines > 0 {
		p.writeNL(tok.newlines)
		return
	}
	// Insert a space whenever needed to avoid fusing adjacent tokens.
	if p.out.Len() == 0 || len(tok.val) == 0 {
		return
	}
	s := p.out.String()
	last := s[len(s)-1]
	first := tok.val[0]
	if last == '\n' || last == ' ' || last == '\t' || last == '(' || last == '[' || last == '{' {
		return
	}
	if (isTSIdentPart(last) && isTSIdentPart(first)) ||
		(last == '+' && first == '+') ||
		(last == '-' && first == '-') ||
		(last == '/' && (first == '/' || first == '*')) ||
		(last == '!' && first == '=') ||
		(last == '<' && (first == '<' || first == '=')) ||
		(last == '>' && (first == '>' || first == '=')) ||
		(last == '=' && (first == '=' || first == '>')) ||
		(last == '.' && first == '.') ||
		(last == '?' && first == '.') {
		p.out.WriteByte(' ')
	}
}

func (p *transpiler) writeRaw(s string) {
	if len(s) > 0 && p.out.Len() > 0 {
		prev := p.out.String()
		last := prev[len(prev)-1]
		first := s[0]
		if isTSIdentPart(last) && isTSIdentPart(first) {
			p.out.WriteByte(' ')
		}
	}
	p.out.WriteString(s)
}

func (p *transpiler) emitTok(t token) {
	p.writeSep(t)
	p.out.WriteString(t.val)
}

func (p *transpiler) run() string {
	// First emit body into a buffer so we can prepend `__esModule` if ESM exports exist.
	i := 0
	for p.at(i).kind != tkEOF {
		i = p.emitStmt(i, true)
	}
	body := p.out.String()
	if !p.hasESMExport {
		return body
	}
	return "Object.defineProperty(exports,\"__esModule\",{value:true});" + body
}

// ---- Statement Emitter -----------------------------------------------------

func (p *transpiler) emitStmt(i int, topLevel bool) int {
	tok := p.at(i)
	if tok.kind == tkEOF {
		return i
	}
	// Empty statement
	if tok.kind == tkPunct && tok.val == ";" {
		p.emitTok(tok)
		return i + 1
	}
	// Block statement
	if tok.kind == tkPunct && tok.val == "{" {
		return p.emitBlock(i)
	}
	// Labeled statement: `label: stmt`
	if tok.kind == tkIdent && p.at(i+1).kind == tkPunct && p.at(i+1).val == ":" {
		// Special case: `label: for await (...)`
		if p.at(i+2).kind == tkIdent && p.at(i+2).val == "for" && p.at(i+3).kind == tkIdent && p.at(i+3).val == "await" {
			return p.emitForAwait(i+2, tok.val)
		}
		p.emitTok(tok)
		p.emitTok(p.at(i + 1))
		return p.emitStmt(i+2, false)
	}

	if tok.kind == tkIdent {
		switch tok.val {
		case "import":
			// Static ESM import vs dynamic `import(...)` / `import.meta`
			next := p.at(i + 1)
			if !(next.kind == tkPunct && (next.val == "(" || next.val == ".")) {
				return p.emitImport(i)
			}
		case "export":
			return p.emitExport(i)
		case "interface":
			if p.isTS && p.at(i+1).kind == tkIdent && !p.at(i+1).nlBefore {
				end := p.skipInterfaceDecl(i)
				p.writeSkippedNewlines(i, end)
				return end
			}
		case "type":
			if p.isTS && p.isTypeAliasDecl(i) {
				end := p.skipTypeAliasDecl(i)
				p.writeSkippedNewlines(i, end)
				return end
			}
		case "declare":
			if p.isTS && !p.at(i+1).nlBefore && p.isDeclareStart(i+1) {
				end := p.skipAmbientDecl(i)
				p.writeSkippedNewlines(i, end)
				return end
			}
		case "namespace", "module":
			if p.isTS && (p.at(i+1).kind == tkIdent || p.at(i+1).kind == tkString) && !p.at(i+1).nlBefore {
				// Ambient / type-only namespace without runtime statements is rare;
				// skip `declare module` (handled above) and type-only namespaces.
				if p.isAmbientNamespace(i) {
					end := p.skipAmbientDecl(i)
					p.writeSkippedNewlines(i, end)
					return end
				}
			}
		case "abstract":
			if p.isTS && p.at(i+1).kind == tkIdent && p.at(i+1).val == "class" && !p.at(i+1).nlBefore {
				p.writeNL(tok.newlines)
				return p.emitClass(i+1, false)
			}
		case "enum":
			if p.isTS && p.at(i+1).kind == tkIdent && !p.at(i+1).nlBefore {
				return p.emitEnum(i, false)
			}
		case "const":
			if p.isTS && p.at(i+1).kind == tkIdent && p.at(i+1).val == "enum" && !p.at(i+1).nlBefore {
				p.writeNL(tok.newlines)
				return p.emitEnum(i+1, false)
			}
			return p.emitVarDecl(i, false)
		case "let", "var":
			return p.emitVarDecl(i, false)
		case "async":
			if p.at(i+1).kind == tkIdent && p.at(i+1).val == "function" && !p.at(i+1).nlBefore {
				return p.emitFunction(i, false)
			}
		case "function":
			return p.emitFunction(i, false)
		case "class":
			return p.emitClass(i, false)
		case "for":
			if p.at(i+1).kind == tkIdent && p.at(i+1).val == "await" && !p.at(i+1).nlBefore {
				return p.emitForAwait(i, "")
			}
			return p.emitFor(i)
		case "if":
			return p.emitIf(i)
		case "while":
			p.emitTok(tok)
			j := p.emitParenExpr(i + 1)
			return p.emitStmt(j, false)
		case "do":
			p.emitTok(tok)
			j := p.emitStmt(i+1, false)
			if p.at(j).kind == tkIdent && p.at(j).val == "while" {
				p.emitTok(p.at(j))
				j = p.emitParenExpr(j + 1)
				if p.at(j).kind == tkPunct && p.at(j).val == ";" {
					p.emitTok(p.at(j))
					j++
				}
			}
			return j
		case "switch":
			p.emitTok(tok)
			j := p.emitParenExpr(i + 1)
			return p.emitSwitchBody(j)
		case "try":
			return p.emitTry(i)
		case "return", "throw":
			p.emitTok(tok)
			j := i + 1
			if p.at(j).kind == tkEOF || p.at(j).nlBefore || (p.at(j).kind == tkPunct && (p.at(j).val == ";" || p.at(j).val == "}")) {
				if p.at(j).kind == tkPunct && p.at(j).val == ";" {
					p.emitTok(p.at(j))
					j++
				}
				return j
			}
			return p.emitExprStmt(j)
		case "break", "continue":
			p.emitTok(tok)
			j := i + 1
			if p.at(j).kind == tkIdent && !p.at(j).nlBefore {
				p.emitTok(p.at(j))
				j++
			}
			if p.at(j).kind == tkPunct && p.at(j).val == ";" {
				p.emitTok(p.at(j))
				j++
			}
			return j
		}
	}
	return p.emitExprStmt(i)
}

func (p *transpiler) emitBlock(i int) int {
	p.emitTok(p.at(i)) // {
	i++
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		i = p.emitStmt(i, false)
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

func (p *transpiler) emitIf(i int) int {
	p.emitTok(p.at(i)) // if
	j := p.emitParenExpr(i + 1)
	j = p.emitStmt(j, false)
	if p.at(j).kind == tkIdent && p.at(j).val == "else" {
		p.emitTok(p.at(j))
		j = p.emitStmt(j+1, false)
	}
	return j
}

func (p *transpiler) emitTry(i int) int {
	p.emitTok(p.at(i)) // try
	j := p.emitBlock(i + 1)
	if p.at(j).kind == tkIdent && p.at(j).val == "catch" {
		p.emitTok(p.at(j))
		j++
		if p.at(j).kind == tkPunct && p.at(j).val == "(" {
			p.emitTok(p.at(j))
			j++
			// Optional catch parameter with optional `: unknown` / `: any` type.
			j = p.emitBindingPattern(j, nil)
			if p.isTS && p.at(j).kind == tkPunct && p.at(j).val == ":" {
				end := p.skipType(j + 1)
				p.writeSkippedNewlines(j, end)
				j = end
			}
			if p.at(j).kind == tkPunct && p.at(j).val == ")" {
				p.emitTok(p.at(j))
				j++
			}
		}
		j = p.emitBlock(j)
	}
	if p.at(j).kind == tkIdent && p.at(j).val == "finally" {
		p.emitTok(p.at(j))
		j = p.emitBlock(j + 1)
	}
	return j
}

func (p *transpiler) emitSwitchBody(i int) int {
	if p.at(i).kind != tkPunct || p.at(i).val != "{" {
		return i
	}
	p.emitTok(p.at(i))
	i++
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		if p.at(i).kind == tkIdent && p.at(i).val == "case" {
			p.emitTok(p.at(i))
			i = p.emitExprUntil(i+1, ":")
			if p.at(i).kind == tkPunct && p.at(i).val == ":" {
				p.emitTok(p.at(i))
				i++
			}
			continue
		}
		if p.at(i).kind == tkIdent && p.at(i).val == "default" && p.at(i+1).kind == tkPunct && p.at(i+1).val == ":" {
			p.emitTok(p.at(i))
			p.emitTok(p.at(i + 1))
			i += 2
			continue
		}
		i = p.emitStmt(i, false)
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

func (p *transpiler) emitFor(i int) int {
	p.emitTok(p.at(i)) // for
	i++
	if p.at(i).kind != tkPunct || p.at(i).val != "(" {
		return i
	}
	p.emitTok(p.at(i)) // (
	i++
	// Init clause: var/let/const or expression
	if p.at(i).kind == tkIdent && (p.at(i).val == "const" || p.at(i).val == "let" || p.at(i).val == "var") {
		p.emitTok(p.at(i))
		i++
		for {
			i = p.emitBindingPattern(i, nil)
			if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "!" {
				i++
			}
			if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
				end := p.skipType(i + 1)
				p.writeSkippedNewlines(i, end)
				i = end
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "=" {
				p.emitTok(p.at(i))
				i = p.emitExprUntil(i+1, ",", ";", ")")
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
				continue
			}
			break
		}
	}
	// Remainder of `for (...)` header (in / of / ; cond ; update)
	depth := 1
	for p.at(i).kind != tkEOF && depth > 0 {
		t := p.at(i)
		if t.kind == tkPunct && t.val == ")" {
			depth--
			p.emitTok(t)
			i++
			break
		}
		if t.kind == tkPunct && t.val == ";" {
			p.emitTok(t)
			i++
			continue
		}
		if t.kind == tkIdent && (t.val == "in" || t.val == "of") {
			p.emitTok(t)
			i++
			continue
		}
		i = p.emitExprUntil(i, ";", ")")
	}
	return p.emitStmt(i, false)
}

// emitForAwait lowers `for await (const/let/var? lhs of expr) body` into an
// ES2017 async/await loop compatible with goja.
func (p *transpiler) emitForAwait(i int, label string) int {
	p.writeNL(p.at(i).newlines)
	i += 2 // skip `for` `await`
	if p.at(i).kind != tkPunct || p.at(i).val != "(" {
		return i
	}
	i++ // skip `(`
	declKw := ""
	if p.at(i).kind == tkIdent && (p.at(i).val == "const" || p.at(i).val == "let" || p.at(i).val == "var") {
		declKw = p.at(i).val
		i++
	}
	// Capture LHS binding into a temporary builder.
	var lhsBuf strings.Builder
	savedOut := p.out
	p.out = lhsBuf
	if declKw != "" {
		i = p.emitBindingPattern(i, nil)
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "!" {
			i++
		}
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
			i = p.skipType(i + 1)
		}
	} else {
		i = p.emitExprUntil(i, "of")
	}
	lhsStr := strings.TrimSpace(p.out.String())
	p.out = savedOut

	if p.at(i).kind == tkIdent && p.at(i).val == "of" {
		i++
	}
	// Capture iterable expression until `)`.
	var iterBuf strings.Builder
	savedOut = p.out
	p.out = iterBuf
	i = p.emitExprUntil(i, ")")
	iterStr := strings.TrimSpace(p.out.String())
	p.out = savedOut
	if p.at(i).kind == tkPunct && p.at(i).val == ")" {
		i++
	}

	itVar := p.fresh("it")
	rVar := p.fresh("r")
	awaitNext := fmt.Sprintf("await %s.next()", itVar)
	awaitRet := fmt.Sprintf("await %s.return()", itVar)
	if p.inAsyncGen {
		awaitNext = fmt.Sprintf("(yield __pi_await(%s.next()))", itVar)
		awaitRet = fmt.Sprintf("(yield __pi_await(%s.return()))", itVar)
	}

	p.writeRaw(fmt.Sprintf("{const %s=__pi_asyncIter(%s);let %s;try{", itVar, iterStr, rVar))
	if label != "" {
		p.writeRaw(label + ":")
	}
	p.writeRaw(fmt.Sprintf("for(;!(%s=%s).done;){", rVar, awaitNext))
	if declKw != "" {
		p.writeRaw(fmt.Sprintf("%s %s=%s.value;", declKw, lhsStr, rVar))
	} else {
		p.writeRaw(fmt.Sprintf("%s=%s.value;", lhsStr, rVar))
	}
	i = p.emitStmt(i, false)
	p.writeRaw(fmt.Sprintf("}}finally{if(%s&&!%s.done&&%s.return)%s;}}", rVar, rVar, itVar, awaitRet))
	return i
}

// ---- ESM Import / Export ---------------------------------------------------

func (p *transpiler) emitImport(i int) int {
	start := i
	i++ // skip `import`
	// `import type ...` -> strip completely
	if p.isTS && p.at(i).kind == tkIdent && p.at(i).val == "type" {
		next := p.at(i + 1)
		// `import type Foo from "..."` / `import type { ... } from "..."` / `import type * as ns from "..."`
		// NOT `import type from "..."` (where `type` is the default import identifier!)
		if !(next.kind == tkIdent && next.val == "from") {
			end := p.skipToStmtEnd(i)
			p.writeSkippedNewlines(start, end)
			return end
		}
	}
	// Side-effect import: `import "mod";`
	if p.at(i).kind == tkString {
		mod := p.at(i).val
		i++
		if p.at(i).kind == tkPunct && p.at(i).val == ";" {
			i++
		}
		p.writeSkippedNewlines(start, i)
		p.writeRaw("require(" + mod + ");")
		return i
	}
	// Parse default, namespace, and named bindings.
	defaultName := ""
	nsName := ""
	type namedImp struct{ orig, local string }
	var named []namedImp
	sawNamedBlock := false

	if p.at(i).kind == tkIdent {
		defaultName = p.at(i).val
		i++
		if p.at(i).kind == tkPunct && p.at(i).val == "," {
			i++
		}
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "*" {
		i++
		if p.at(i).kind == tkIdent && p.at(i).val == "as" {
			i++
		}
		nsName = p.at(i).val
		i++
	} else if p.at(i).kind == tkPunct && p.at(i).val == "{" {
		sawNamedBlock = true
		i++
		for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
			// Inline `type` specifier: `import { type Foo, type Bar as Baz, ok } from "..."`
			if p.isTS && p.at(i).kind == tkIdent && p.at(i).val == "type" &&
				p.at(i+1).kind == tkIdent && p.at(i+1).val != "as" {
				i += 2
				if p.at(i).kind == tkIdent && p.at(i).val == "as" {
					i += 2
				}
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					i++
				}
				continue
			}
			orig := p.at(i).val
			local := orig
			i++
			if p.at(i).kind == tkIdent && p.at(i).val == "as" {
				local = p.at(i + 1).val
				i += 2
			}
			named = append(named, namedImp{orig: orig, local: local})
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				i++
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "}" {
			i++
		}
	}
	if p.at(i).kind == tkIdent && p.at(i).val == "from" {
		i++
	}
	mod := p.at(i).val
	if p.at(i).kind == tkString {
		i++
	}
	// Skip optional import attributes: `with { type: "json" }` / `assert { ... }`
	if p.at(i).kind == tkIdent && (p.at(i).val == "with" || p.at(i).val == "assert") && p.at(i+1).kind == tkPunct && p.at(i+1).val == "{" {
		i = p.skipBalanced(i + 1)
	}
	if p.at(i).kind == tkPunct && p.at(i).val == ";" {
		i++
	}
	p.writeSkippedNewlines(start, i)

	// If every specifier was `type` (e.g. `import { type A, type B } from "..."`), omit completely!
	if defaultName == "" && nsName == "" && len(named) == 0 && sawNamedBlock {
		return i
	}

	tmp := p.fresh("m")
	p.writeRaw("const " + tmp + "=require(" + mod + ");")
	if nsName != "" {
		p.writeRaw("const " + nsName + "=" + tmp + ";")
	}
	if defaultName != "" {
		p.writeRaw("const " + defaultName + "=__pi_importDefault(" + tmp + ");")
	}
	for _, n := range named {
		if n.orig == "default" {
			p.writeRaw("const " + n.local + "=__pi_importDefault(" + tmp + ");")
		} else if isTSIdentStart(n.orig[0]) {
			p.writeRaw("const " + n.local + "=" + tmp + "." + n.orig + ";")
		} else {
			p.writeRaw("const " + n.local + "=" + tmp + "[" + n.orig + "];")
		}
	}
	return i
}

func (p *transpiler) emitExport(i int) int {
	start := i
	p.writeNL(p.at(i).newlines)
	i++ // skip `export`
	tok := p.at(i)

	// `export type ...` -> strip completely
	if p.isTS && tok.kind == tkIdent && tok.val == "type" {
		next := p.at(i + 1)
		if (next.kind == tkPunct && next.val == "{") || (next.kind == tkPunct && next.val == "*") || next.kind == tkIdent {
			end := p.skipToStmtEnd(i)
			p.writeSkippedNewlines(start+1, end)
			return end
		}
	}
	// `export interface ...` -> strip completely
	if p.isTS && tok.kind == tkIdent && tok.val == "interface" {
		end := p.skipInterfaceDecl(i)
		p.writeSkippedNewlines(start+1, end)
		return end
	}
	// `export declare ...` -> strip completely
	if p.isTS && tok.kind == tkIdent && tok.val == "declare" {
		end := p.skipAmbientDecl(i)
		p.writeSkippedNewlines(start+1, end)
		return end
	}

	p.hasESMExport = true

	// `export default ...`
	if tok.kind == tkIdent && tok.val == "default" {
		i++
		nt := p.at(i)
		// `export default function [name](...) { ... }`
		if nt.kind == tkIdent && (nt.val == "function" || (nt.val == "async" && p.at(i+1).kind == tkIdent && p.at(i+1).val == "function")) {
			nameIdx := i + 1
			if nt.val == "async" {
				nameIdx = i + 2
			}
			if p.at(nameIdx).kind == tkPunct && p.at(nameIdx).val == "*" {
				nameIdx++
			}
			if p.at(nameIdx).kind == tkIdent {
				fnName := p.at(nameIdx).val
				end := p.emitFunction(i, false)
				p.writeRaw("exports.default=" + fnName + ";")
				return end
			}
			p.writeRaw("exports.default=")
			end := p.emitFunction(i, true)
			p.writeRaw(";")
			return end
		}
		// `export default [abstract] class [name] { ... }`
		if nt.kind == tkIdent && (nt.val == "class" || (nt.val == "abstract" && p.at(i+1).kind == tkIdent && p.at(i+1).val == "class")) {
			clsIdx := i
			if nt.val == "abstract" {
				clsIdx = i + 1
			}
			if p.at(clsIdx+1).kind == tkIdent && p.at(clsIdx+1).val != "extends" && p.at(clsIdx+1).val != "implements" {
				clsName := p.at(clsIdx + 1).val
				end := p.emitClass(clsIdx, false)
				p.writeRaw("exports.default=" + clsName + ";")
				return end
			}
			p.writeRaw("exports.default=")
			end := p.emitClass(clsIdx, true)
			p.writeRaw(";")
			return end
		}
		p.writeRaw("exports.default=")
		return p.emitExprStmt(i)
	}

	// `export * [as ns] from "mod"`
	if tok.kind == tkPunct && tok.val == "*" {
		i++
		nsName := ""
		if p.at(i).kind == tkIdent && p.at(i).val == "as" {
			nsName = p.at(i + 1).val
			i += 2
		}
		if p.at(i).kind == tkIdent && p.at(i).val == "from" {
			i++
		}
		mod := p.at(i).val
		if p.at(i).kind == tkString {
			i++
		}
		if p.at(i).kind == tkPunct && p.at(i).val == ";" {
			i++
		}
		if nsName != "" {
			p.writeRaw("exports." + nsName + "=require(" + mod + ");")
		} else {
			p.writeRaw("__pi_exportStar(require(" + mod + "),exports);")
		}
		return i
	}

	// `export { a, b as c, type D } [from "mod"]`
	if tok.kind == tkPunct && tok.val == "{" {
		type expSpec struct{ orig, exported string }
		var specs []expSpec
		i++
		for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
			if p.isTS && p.at(i).kind == tkIdent && p.at(i).val == "type" &&
				p.at(i+1).kind == tkIdent && p.at(i+1).val != "as" {
				i += 2
				if p.at(i).kind == tkIdent && p.at(i).val == "as" {
					i += 2
				}
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					i++
				}
				continue
			}
			orig := p.at(i).val
			exported := orig
			i++
			if p.at(i).kind == tkIdent && p.at(i).val == "as" {
				exported = p.at(i + 1).val
				i += 2
			}
			specs = append(specs, expSpec{orig: orig, exported: exported})
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				i++
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "}" {
			i++
		}
		if p.at(i).kind == tkIdent && p.at(i).val == "from" {
			i++
			mod := p.at(i).val
			if p.at(i).kind == tkString {
				i++
			}
			if p.at(i).kind == tkPunct && p.at(i).val == ";" {
				i++
			}
			if len(specs) == 0 {
				return i
			}
			tmp := p.fresh("re")
			p.writeRaw("const " + tmp + "=require(" + mod + ");")
			for _, sp := range specs {
				if sp.orig == "default" {
					p.writeRaw("exports." + sp.exported + "=__pi_importDefault(" + tmp + ");")
				} else {
					p.writeRaw("exports." + sp.exported + "=" + tmp + "." + sp.orig + ";")
				}
			}
			return i
		}
		if p.at(i).kind == tkPunct && p.at(i).val == ";" {
			i++
		}
		for _, sp := range specs {
			p.emitLiveExport(sp.exported, sp.orig)
		}
		return i
	}

	// `export const/let/var/function/async function/class/abstract class/enum`
	if tok.kind == tkIdent {
		switch tok.val {
		case "const":
			if p.isTS && p.at(i+1).kind == tkIdent && p.at(i+1).val == "enum" {
				return p.emitEnum(i+1, true)
			}
			return p.emitVarDecl(i, true)
		case "let", "var":
			return p.emitVarDecl(i, true)
		case "enum":
			if p.isTS {
				return p.emitEnum(i, true)
			}
		case "function", "async":
			nameIdx := i + 1
			if tok.val == "async" {
				nameIdx = i + 2
			}
			if p.at(nameIdx).kind == tkPunct && p.at(nameIdx).val == "*" {
				nameIdx++
			}
			fnName := p.at(nameIdx).val
			// Check overload signature (no body): strip without exporting twice.
			end := p.emitFunction(i, false)
			if p.wasFunctionOverload(i, end) {
				return end
			}
			if fnName != "" {
				p.emitLiveExport(fnName, fnName)
			}
			return end
		case "abstract":
			if p.isTS && p.at(i+1).kind == tkIdent && p.at(i+1).val == "class" {
				clsName := p.at(i + 2).val
				end := p.emitClass(i+1, false)
				if clsName != "" {
					p.emitLiveExport(clsName, clsName)
				}
				return end
			}
		case "class":
			clsName := p.at(i + 1).val
			end := p.emitClass(i, false)
			if clsName != "" {
				p.emitLiveExport(clsName, clsName)
			}
			return end
		}
	}
	return p.emitStmt(i, true)
}

func (p *transpiler) emitLiveExport(exportName, localName string) {
	p.writeRaw(fmt.Sprintf("Object.defineProperty(exports,%q,{enumerable:true,configurable:true,get:function(){return %s;}});", exportName, localName))
}

// ---- Declarations (var, function, class, enum) -----------------------------

func (p *transpiler) emitVarDecl(i int, exported bool) int {
	p.emitTok(p.at(i)) // const / let / var
	i++
	var names []string
	for {
		i = p.emitBindingPattern(i, &names)
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "!" {
			i++
		}
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
			end := p.skipType(i + 1)
			p.writeSkippedNewlines(i, end)
			i = end
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "=" {
			p.emitTok(p.at(i))
			i = p.emitExprUntil(i+1, ",", ";")
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "," {
			p.emitTok(p.at(i))
			i++
			continue
		}
		break
	}
	if p.at(i).kind == tkPunct && p.at(i).val == ";" {
		p.emitTok(p.at(i))
		i++
	} else if exported {
		p.writeRaw(";")
	}
	if exported {
		for _, n := range names {
			p.emitLiveExport(n, n)
		}
	}
	return i
}

// emitBindingPattern emits an identifier, `{ ... }`, or `[ ... ]` binding
// pattern, recording bound identifier names in `names` if non-nil.
func (p *transpiler) emitBindingPattern(i int, names *[]string) int {
	t := p.at(i)
	if t.kind == tkPunct && t.val == "..." {
		p.emitTok(t)
		return p.emitBindingPattern(i+1, names)
	}
	if t.kind == tkIdent {
		p.emitTok(t)
		if names != nil {
			*names = append(*names, t.val)
		}
		return i + 1
	}
	if t.kind == tkPunct && t.val == "{" {
		p.emitTok(t)
		i++
		for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
			if p.at(i).kind == tkPunct && p.at(i).val == "..." {
				p.emitTok(p.at(i))
				i = p.emitBindingPattern(i+1, names)
			} else if p.at(i).kind == tkPunct && p.at(i).val == "[" {
				// Computed property key `[expr]: binding`
				p.emitTok(p.at(i))
				i = p.emitExprUntil(i+1, "]")
				if p.at(i).kind == tkPunct && p.at(i).val == "]" {
					p.emitTok(p.at(i))
					i++
				}
				if p.at(i).kind == tkPunct && p.at(i).val == ":" {
					p.emitTok(p.at(i))
					i = p.emitBindingPattern(i+1, names)
				}
			} else {
				// `prop` or `prop: binding` or `prop = def`
				keyTok := p.at(i)
				p.emitTok(keyTok)
				i++
				if p.at(i).kind == tkPunct && p.at(i).val == ":" {
					p.emitTok(p.at(i))
					i = p.emitBindingPattern(i+1, names)
				} else if names != nil && keyTok.kind == tkIdent {
					*names = append(*names, keyTok.val)
				}
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "=" {
				p.emitTok(p.at(i))
				i = p.emitExprUntil(i+1, ",", "}")
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "}" {
			p.emitTok(p.at(i))
			i++
		}
		return i
	}
	if t.kind == tkPunct && t.val == "[" {
		p.emitTok(t)
		i++
		for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "]") {
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
				continue
			}
			i = p.emitBindingPattern(i, names)
			if p.at(i).kind == tkPunct && p.at(i).val == "=" {
				p.emitTok(p.at(i))
				i = p.emitExprUntil(i+1, ",", "]")
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "]" {
			p.emitTok(p.at(i))
			i++
		}
		return i
	}
	return i
}

// wasFunctionOverload checks whether a function declaration at [start, end) had no `{` body.
func (p *transpiler) wasFunctionOverload(start, end int) bool {
	if !p.isTS || end <= start {
		return false
	}
	last := p.at(end - 1)
	return !(last.kind == tkPunct && last.val == "}")
}

func (p *transpiler) emitFunction(i int, isExpr bool) int {
	start := i
	// Check if this is a TS overload signature (no `{` body after params & return type).
	if p.isTS && !isExpr {
		if ovEnd, ok := p.checkFuncOverload(i); ok {
			p.writeSkippedNewlines(start, ovEnd)
			return ovEnd
		}
	}
	isAsync := false
	isGen := false
	if p.at(i).kind == tkIdent && p.at(i).val == "async" {
		isAsync = true
		i++
	}
	fnTok := p.at(i)
	if fnTok.kind == tkIdent && fnTok.val == "function" {
		i++
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "*" {
		isGen = true
		i++
	}
	if isAsync && isGen {
		// Lower `async function* name(params) { body }` to
		// `function name(params) { return __pi_asyncGen(function*() { body }, this); }`.
		p.writeNL(p.at(start).newlines)
		p.writeRaw("function")
	} else {
		if isAsync {
			p.emitTok(p.at(start))
		}
		p.emitTok(fnTok)
		if isGen {
			p.writeRaw("*")
		}
	}
	if p.at(i).kind == tkIdent {
		p.emitTok(p.at(i))
		i++
	}
	// Generic type params `<T, U extends V>`
	if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "<" {
		if end, ok := p.skipAngleTypeArgs(i); ok {
			p.writeSkippedNewlines(i, end)
			i = end
		}
	}
	// Parameters `(...)`
	savedAG := p.inAsyncGen
	p.inAsyncGen = false
	i, _ = p.emitParamList(i, false)
	// Return type `: Type`
	if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
		end := p.skipType(i + 1)
		p.writeSkippedNewlines(i, end)
		i = end
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "{" {
		if isAsync && isGen {
			p.writeRaw("{return __pi_asyncGen(function*()")
			p.inAsyncGen = true
			i = p.emitBlock(i)
			p.writeRaw(",this);}")
		} else {
			p.inAsyncGen = false
			i = p.emitBlock(i)
		}
	}
	p.inAsyncGen = savedAG
	return i
}

func (p *transpiler) checkFuncOverload(i int) (int, bool) {
	j := i
	if p.at(j).kind == tkIdent && p.at(j).val == "async" {
		j++
	}
	if p.at(j).kind != tkIdent || p.at(j).val != "function" {
		return 0, false
	}
	j++
	if p.at(j).kind == tkPunct && p.at(j).val == "*" {
		j++
	}
	if p.at(j).kind != tkIdent {
		return 0, false
	}
	j++
	if p.at(j).kind == tkPunct && p.at(j).val == "<" {
		if end, ok := p.skipAngleTypeArgs(j); ok {
			j = end
		}
	}
	if p.at(j).kind != tkPunct || p.at(j).val != "(" {
		return 0, false
	}
	j = p.skipBalanced(j)
	if p.at(j).kind == tkPunct && p.at(j).val == ":" {
		j = p.skipType(j + 1)
	}
	if p.at(j).kind == tkPunct && p.at(j).val == "{" {
		return 0, false
	}
	if p.at(j).kind == tkPunct && p.at(j).val == ";" {
		j++
	}
	return j, true
}

// emitParamList emits `(...)` stripping TS parameter types, `?`, `this: T`,
// and constructor parameter property modifiers (returning captured property names).
func (p *transpiler) emitParamList(i int, isCtor bool) (int, []string) {
	if p.at(i).kind != tkPunct || p.at(i).val != "(" {
		return i, nil
	}
	p.emitTok(p.at(i)) // (
	i++
	var ctorProps []string
	firstParam := true
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == ")") {
		// Skip decorators on parameters if any
		for p.at(i).kind == tkPunct && p.at(i).val == "@" {
			i = p.skipDecorator(i)
		}
		// Drop TS `this: Type` pseudo-parameter (always first param).
		if p.isTS && firstParam && p.at(i).kind == tkIdent && p.at(i).val == "this" &&
			p.at(i+1).kind == tkPunct && p.at(i+1).val == ":" {
			end := p.skipType(i + 2)
			if p.at(end).kind == tkPunct && p.at(end).val == "," {
				end++
			}
			p.writeSkippedNewlines(i, end)
			i = end
			firstParam = false
			continue
		}
		firstParam = false
		// Constructor parameter properties: `public` / `private` / `protected` / `readonly` / `override`
		isPropParam := false
		if p.isTS && isCtor {
			for p.at(i).kind == tkIdent && isParamPropMod(p.at(i).val) {
				if p.at(i+1).kind == tkIdent || (p.at(i+1).kind == tkPunct && (p.at(i+1).val == "{" || p.at(i+1).val == "[")) {
					isPropParam = true
					p.writeNL(p.at(i).newlines)
					i++
					continue
				}
				break
			}
		}
		var paramNames []string
		i = p.emitBindingPattern(i, &paramNames)
		if isPropParam && len(paramNames) == 1 {
			ctorProps = append(ctorProps, paramNames[0])
		}
		// Optional `?`
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "?" {
			i++
		}
		// Type annotation `: Type`
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
			end := p.skipType(i + 1)
			p.writeSkippedNewlines(i, end)
			i = end
		}
		// Default value `= expr`
		if p.at(i).kind == tkPunct && p.at(i).val == "=" {
			p.emitTok(p.at(i))
			i = p.emitExprUntil(i+1, ",", ")")
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "," {
			p.emitTok(p.at(i))
			i++
		}
	}
	if p.at(i).kind == tkPunct && p.at(i).val == ")" {
		p.emitTok(p.at(i))
		i++
	}
	return i, ctorProps
}

func isParamPropMod(w string) bool {
	switch w {
	case "public", "private", "protected", "readonly", "override":
		return true
	}
	return false
}

func (p *transpiler) emitClass(i int, isExpr bool) int {
	p.emitTok(p.at(i)) // class
	i++
	if p.at(i).kind == tkIdent && p.at(i).val != "extends" && p.at(i).val != "implements" {
		p.emitTok(p.at(i))
		i++
	}
	// Class type parameters `<T, U>`
	if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "<" {
		if end, ok := p.skipAngleTypeArgs(i); ok {
			p.writeSkippedNewlines(i, end)
			i = end
		}
	}
	// `extends Base<T>`
	if p.at(i).kind == tkIdent && p.at(i).val == "extends" {
		p.emitTok(p.at(i))
		i = p.emitExprUntil(i+1, "{", "implements")
	}
	// `implements I1<T>, I2`
	if p.isTS && p.at(i).kind == tkIdent && p.at(i).val == "implements" {
		j := i + 1
		for p.at(j).kind != tkEOF && !(p.at(j).kind == tkPunct && p.at(j).val == "{") {
			j = p.skipType(j)
			if p.at(j).kind == tkPunct && p.at(j).val == "," {
				j++
			}
		}
		p.writeSkippedNewlines(i, j)
		i = j
	}
	if p.at(i).kind != tkPunct || p.at(i).val != "{" {
		return i
	}
	p.emitTok(p.at(i)) // {
	i++
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		i = p.emitClassMember(i)
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

func (p *transpiler) emitClassMember(i int) int {
	tok := p.at(i)
	if tok.kind == tkPunct && tok.val == ";" {
		p.emitTok(tok)
		return i + 1
	}
	// Static block: `static { ... }`
	if tok.kind == tkIdent && tok.val == "static" && p.at(i+1).kind == tkPunct && p.at(i+1).val == "{" {
		p.emitTok(tok)
		return p.emitBlock(i + 1)
	}
	// Skip member decorators
	for p.at(i).kind == tkPunct && p.at(i).val == "@" {
		i = p.skipDecorator(i)
	}
	// `declare` field inside class -> strip completely
	if p.isTS && p.at(i).kind == tkIdent && p.at(i).val == "declare" && p.looksLikeModifier(i) {
		end := p.skipClassFieldOrSig(i + 1)
		p.writeSkippedNewlines(i, end)
		return end
	}
	// Collect modifiers: `public`/`private`/`protected`/`readonly`/`override`/`abstract` (strip in TS)
	// and `static`/`async`/`get`/`set`/`*` (keep).
	start := i
	isAbstract := false
	isStatic := false
	isAsync := false
	isAccessor := "" // "get" or "set"
	isGenerator := false

	for p.at(i).kind == tkIdent {
		w := p.at(i).val
		if p.isTS && (w == "public" || w == "private" || w == "protected" || w == "readonly" || w == "override" || w == "abstract" || w == "declare") {
			if p.looksLikeModifier(i) {
				if w == "abstract" {
					isAbstract = true
				}
				p.writeNL(p.at(i).newlines)
				i++
				continue
			}
			break
		}
		if w == "static" && p.looksLikeModifier(i) {
			isStatic = true
			i++
			continue
		}
		if w == "async" && !p.at(i+1).nlBefore && p.looksLikeModifier(i) {
			isAsync = true
			i++
			continue
		}
		if (w == "get" || w == "set") && p.looksLikeModifier(i) {
			isAccessor = w
			i++
			continue
		}
		break
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "*" {
		isGenerator = true
		i++
	}
	// Index signature `[key: string]: T;` -> strip completely in TS
	if p.isTS && !isStatic && !isAsync && isAccessor == "" && !isGenerator &&
		p.at(i).kind == tkPunct && p.at(i).val == "[" && p.isIndexSignature(i) {
		end := p.skipClassFieldOrSig(i)
		p.writeSkippedNewlines(start, end)
		return end
	}
	// Abstract member has no implementation -> strip completely
	if isAbstract {
		end := p.skipClassFieldOrSig(i)
		p.writeSkippedNewlines(start, end)
		return end
	}

	// Scan member name (identifier, `#priv`, string, number, or `[computed]`)
	nameStart := i
	var nameEnd int
	isCtor := false
	if p.at(i).kind == tkPunct && p.at(i).val == "[" {
		nameEnd = p.skipBalanced(i)
	} else {
		if p.at(i).kind == tkIdent && p.at(i).val == "constructor" && !isStatic && !isAsync && isAccessor == "" {
			isCtor = true
		}
		nameEnd = i + 1
	}

	afterName := nameEnd
	// Optional `?` or `!` after member name
	if p.isTS && p.at(afterName).kind == tkPunct && (p.at(afterName).val == "?" || p.at(afterName).val == "!") {
		afterName++
	}

	// Method / constructor / getter / setter: followed by `<...>` or `(`
	isMethod := false
	if p.at(afterName).kind == tkPunct && p.at(afterName).val == "(" {
		isMethod = true
	} else if p.isTS && p.at(afterName).kind == tkPunct && p.at(afterName).val == "<" {
		if end, ok := p.skipAngleTypeArgs(afterName); ok && p.at(end).kind == tkPunct && p.at(end).val == "(" {
			isMethod = true
		}
	}

	if isMethod {
		// Check for overload signature (no `{` body)
		j := afterName
		if p.isTS && p.at(j).kind == tkPunct && p.at(j).val == "<" {
			if end, ok := p.skipAngleTypeArgs(j); ok {
				j = end
			}
		}
		j = p.skipBalanced(j)
		if p.isTS && p.at(j).kind == tkPunct && p.at(j).val == ":" {
			j = p.skipType(j + 1)
		}
		if p.at(j).kind != tkPunct || p.at(j).val != "{" {
			if p.at(j).kind == tkPunct && p.at(j).val == ";" {
				j++
			}
			p.writeSkippedNewlines(start, j)
			return j
		}
		// Emit kept modifiers + name + params + body
		if isStatic {
			p.writeRaw("static ")
		}
		isAsyncGenMethod := isAsync && isGenerator
		if isAsync && !isAsyncGenMethod {
			p.writeRaw("async ")
		}
		if isAccessor != "" {
			p.writeRaw(isAccessor + " ")
		}
		if isGenerator && !isAsyncGenMethod {
			p.writeRaw("*")
		}
		savedAG := p.inAsyncGen
		p.inAsyncGen = false
		p.emitMemberName(nameStart, nameEnd)
		k := afterName
		if p.isTS && p.at(k).kind == tkPunct && p.at(k).val == "<" {
			if end, ok := p.skipAngleTypeArgs(k); ok {
				p.writeSkippedNewlines(k, end)
				k = end
			}
		}
		k, ctorProps := p.emitParamList(k, isCtor)
		if p.isTS && p.at(k).kind == tkPunct && p.at(k).val == ":" {
			end := p.skipType(k + 1)
			p.writeSkippedNewlines(k, end)
			k = end
		}
		var end int
		if isAsyncGenMethod {
			p.writeRaw("{return __pi_asyncGen(function*()")
			p.inAsyncGen = true
			end = p.emitBlock(k)
			p.writeRaw(",this);}")
		} else if isCtor && len(ctorProps) > 0 {
			end = p.emitCtorBodyWithProps(k, ctorProps)
		} else {
			end = p.emitBlock(k)
		}
		p.inAsyncGen = savedAG
		return end
	}

	// Field declaration: `x?: Type = init;` or `x: Type;`
	k := afterName
	if p.isTS && p.at(k).kind == tkPunct && p.at(k).val == ":" {
		k = p.skipType(k + 1)
	}
	hasInit := p.at(k).kind == tkPunct && p.at(k).val == "="
	if !hasInit && p.isTS {
		// Uninitialized TS field declaration (`private foo?: Bar;`): strip completely
		// (matches esbuild/TS `useDefineForClassFields: false`, avoiding overwriting
		// base class properties with `undefined`).
		if p.at(k).kind == tkPunct && p.at(k).val == ";" {
			k++
		}
		p.writeSkippedNewlines(start, k)
		return k
	}
	if isStatic {
		p.writeRaw("static ")
	}
	p.emitMemberName(nameStart, nameEnd)
	if hasInit {
		p.emitTok(p.at(k)) // =
		k = p.emitExprUntil(k+1, ";", "}")
	}
	if p.at(k).kind == tkPunct && p.at(k).val == ";" {
		p.emitTok(p.at(k))
		k++
	} else {
		p.writeRaw(";")
	}
	return k
}

func (p *transpiler) emitMemberName(from, to int) {
	if p.at(from).kind == tkPunct && p.at(from).val == "[" {
		p.emitTok(p.at(from))
		j := p.emitExprUntil(from+1, "]")
		if p.at(j).kind == tkPunct && p.at(j).val == "]" {
			p.emitTok(p.at(j))
		}
		return
	}
	p.emitTok(p.at(from))
}

func (p *transpiler) emitCtorBodyWithProps(i int, props []string) int {
	p.emitTok(p.at(i)) // {
	i++
	injected := false
	emitProps := func() {
		if injected {
			return
		}
		injected = true
		for _, pr := range props {
			p.writeRaw(fmt.Sprintf("this.%s=%s;", pr, pr))
		}
	}
	// If the first statement starts with `super(...)`, inject right after it.
	if p.at(i).kind == tkIdent && p.at(i).val == "super" {
		i = p.emitStmt(i, false)
		emitProps()
	} else {
		emitProps()
	}
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		i = p.emitStmt(i, false)
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

// looksLikeModifier reports whether the identifier at i is a class member
// modifier rather than the member's own name (e.g. `readonly = 1` or `get()`).
func (p *transpiler) looksLikeModifier(i int) bool {
	next := p.at(i + 1)
	if next.kind == tkIdent || next.kind == tkString || next.kind == tkNumber {
		return true
	}
	if next.kind == tkPunct && (next.val == "[" || next.val == "*") {
		return true
	}
	return false
}

func (p *transpiler) isIndexSignature(i int) bool {
	// `[ident: Type]: Type`
	return p.at(i+1).kind == tkIdent && p.at(i+2).kind == tkPunct && p.at(i+2).val == ":"
}

func (p *transpiler) skipClassFieldOrSig(i int) int {
	for p.at(i).kind != tkEOF {
		t := p.at(i)
		if t.kind == tkPunct && t.val == ";" {
			return i + 1
		}
		if t.kind == tkPunct && t.val == "}" {
			return i
		}
		if t.kind == tkPunct && (t.val == "(" || t.val == "[" || t.val == "{") {
			i = p.skipBalanced(i)
			continue
		}
		if t.kind == tkPunct && t.val == ":" {
			i = p.skipType(i + 1)
			continue
		}
		i++
		if p.at(i).nlBefore && !(p.at(i).kind == tkPunct && (p.at(i).val == "|" || p.at(i).val == "&" || p.at(i).val == "=")) {
			break
		}
	}
	return i
}

func (p *transpiler) emitEnum(i int, exported bool) int {
	p.writeNL(p.at(i).newlines)
	i++ // skip `enum`
	name := p.at(i).val
	i++
	if p.at(i).kind != tkPunct || p.at(i).val != "{" {
		return i
	}
	i++
	p.writeRaw(fmt.Sprintf("var %s;(function(%s){", name, name))
	autoVal := 0
	hasAuto := true
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		keyTok := p.at(i)
		keyStr := keyTok.val
		if keyTok.kind == tkIdent {
			keyStr = fmt.Sprintf("%q", keyTok.val)
		}
		i++
		if p.at(i).kind == tkPunct && p.at(i).val == "=" {
			i++
			// Capture initializer expression
			var initBuf strings.Builder
			saved := p.out
			p.out = initBuf
			i = p.emitExprUntil(i, ",", "}")
			initExpr := strings.TrimSpace(p.out.String())
			p.out = saved
			if len(initExpr) > 0 && (initExpr[0] == '"' || initExpr[0] == '\'' || initExpr[0] == '`') {
				p.writeRaw(fmt.Sprintf("%s[%s]=%s;", name, keyStr, initExpr))
				hasAuto = false
			} else {
				p.writeRaw(fmt.Sprintf("%s[%s[%s]=%s]=%s;", name, name, keyStr, initExpr, keyStr))
				var parsed int
				if _, err := fmt.Sscanf(initExpr, "%d", &parsed); err == nil {
					autoVal = parsed + 1
					hasAuto = true
				} else {
					hasAuto = false
				}
			}
		} else if hasAuto {
			p.writeRaw(fmt.Sprintf("%s[%s[%s]=%d]=%s;", name, name, keyStr, autoVal, keyStr))
			autoVal++
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "," {
			i++
		}
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		i++
	}
	p.writeRaw(fmt.Sprintf("})(%s||(%s={}));", name, name))
	if exported {
		p.emitLiveExport(name, name)
	}
	return i
}

// ---- Expression Emitter ----------------------------------------------------

func (p *transpiler) emitExprStmt(i int) int {
	i = p.emitExprUntil(i, ";")
	if p.at(i).kind == tkPunct && p.at(i).val == ";" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

func (p *transpiler) emitParenExpr(i int) int {
	if p.at(i).kind != tkPunct || p.at(i).val != "(" {
		return i
	}
	p.emitTok(p.at(i))
	i = p.emitExprUntil(i+1, ")")
	if p.at(i).kind == tkPunct && p.at(i).val == ")" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

// emitExprUntil emits an expression stopping at any top-level token in `stops`
// (or at an ASI statement boundary when `stops` is `";"`).
func (p *transpiler) emitExprUntil(i int, stops ...string) int {
	stopSet := func(t token) bool {
		for _, s := range stops {
			if (t.kind == tkPunct || t.kind == tkIdent) && t.val == s {
				return true
			}
		}
		return false
	}
	stopOnASI := len(stops) == 1 && stops[0] == ";"
	expectOperand := true

	for p.at(i).kind != tkEOF {
		t := p.at(i)
		if stopSet(t) {
			break
		}
		if t.kind == tkPunct && (t.val == "}" || t.val == ")" || t.val == "]") {
			break
		}
		// ASI check: if we just finished a value and the next token starts on a
		// new line and CANNOT continue an expression, stop the statement.
		if stopOnASI && !expectOperand && t.nlBefore && !canContinueExprAfterNL(t) {
			break
		}

		// 1. TypeScript `as Type` / `satisfies Type`
		if p.isTS && !expectOperand && !t.nlBefore && t.kind == tkIdent && (t.val == "as" || t.val == "satisfies") {
			end := p.skipType(i + 1)
			p.writeSkippedNewlines(i, end)
			i = end
			// `expectOperand` stays false so chained `x as unknown as Foo` works.
			continue
		}

		// 2. TypeScript non-null assertion `expr!`
		if p.isTS && !expectOperand && !t.nlBefore && t.kind == tkPunct && t.val == "!" {
			i++
			continue
		}

		// 3. TypeScript generic call / new / tagged template / extends clause:
		// `fn<T>(...)` / `fn<T>\`...\`` / `extends Base<T> {`
		if p.isTS && !expectOperand && t.kind == tkPunct && t.val == "<" {
			if end, ok := p.skipAngleTypeArgs(i); ok {
				nt := p.at(end)
				if (nt.kind == tkPunct && (nt.val == "(" || nt.val == "?." || nt.val == "{")) ||
					(nt.kind == tkIdent && nt.val == "implements") ||
					nt.kind == tkTemplate {
					p.writeSkippedNewlines(i, end)
					i = end
					continue
				}
			}
		}

		// 4. Arrow function with generic type params: `<T>(...) => ...` or `async <T>(...) => ...`
		if p.isTS && expectOperand {
			if t.kind == tkPunct && t.val == "<" {
				if arrowEnd, hasBlock, ok := p.tryEmitGenericArrow(i, false); ok {
					i = arrowEnd
					expectOperand = !hasBlock
					continue
				}
			}
			if t.kind == tkIdent && t.val == "async" && !p.at(i+1).nlBefore && p.at(i+1).kind == tkPunct && p.at(i+1).val == "<" {
				if arrowEnd, hasBlock, ok := p.tryEmitGenericArrow(i, true); ok {
					i = arrowEnd
					expectOperand = !hasBlock
					continue
				}
			}
		}

		// 5. Arrow function `(params): Ret => ...` or `async (params): Ret => ...`
		if expectOperand && t.kind == tkPunct && t.val == "(" {
			if arrowEnd, hasBlock, ok := p.tryEmitParenArrow(i, false); ok {
				i = arrowEnd
				expectOperand = !hasBlock
				continue
			}
		}
		if expectOperand && t.kind == tkIdent && t.val == "async" && !p.at(i+1).nlBefore && p.at(i+1).kind == tkPunct && p.at(i+1).val == "(" {
			if arrowEnd, hasBlock, ok := p.tryEmitParenArrow(i, true); ok {
				i = arrowEnd
				expectOperand = !hasBlock
				continue
			}
		}

		// 6. Function / class expressions
		if expectOperand && t.kind == tkIdent {
			if t.val == "function" || (t.val == "async" && !p.at(i+1).nlBefore && p.at(i+1).kind == tkIdent && p.at(i+1).val == "function") {
				i = p.emitFunction(i, true)
				expectOperand = false
				continue
			}
			if t.val == "class" {
				i = p.emitClass(i, true)
				expectOperand = false
				continue
			}
		}

		// 6b. Inside a lowered async generator, transform `await` / `yield` / `yield*`.
		if p.inAsyncGen && expectOperand && t.kind == tkIdent {
			if t.val == "await" {
				p.writeNL(t.newlines)
				p.writeRaw("(yield __pi_await(")
				i = p.emitUnaryExpr(i + 1)
				p.writeRaw("))")
				expectOperand = false
				continue
			}
			if t.val == "yield" {
				p.writeNL(t.newlines)
				j := i + 1
				if p.at(j).kind == tkPunct && p.at(j).val == "*" && !p.at(j).nlBefore {
					p.writeRaw("(yield __pi_yieldStar(")
					i = p.emitExprUntil(j+1, ",", ";", ")", "]", "}")
					p.writeRaw("))")
					expectOperand = false
					continue
				}
				// Bare `yield` (no argument before newline / `;` / `)` / `]` / `}` / `,`)
				nt := p.at(j)
				if nt.kind == tkEOF || nt.nlBefore || (nt.kind == tkPunct && (nt.val == ";" || nt.val == ")" || nt.val == "]" || nt.val == "}" || nt.val == ",")) {
					p.writeRaw("(yield __pi_yield(undefined))")
					i = j
					expectOperand = false
					continue
				}
				p.writeRaw("(yield __pi_yield(")
				i = p.emitExprUntil(j, ",", ";", ")", "]", "}")
				p.writeRaw("))")
				expectOperand = false
				continue
			}
		}

		// 7. `import.meta.*` and dynamic `import(...)`
		if expectOperand && t.kind == tkIdent && t.val == "import" {
			if p.at(i+1).kind == tkPunct && p.at(i+1).val == "." &&
				p.at(i+2).kind == tkIdent && p.at(i+2).val == "meta" {
				if p.at(i+3).kind == tkPunct && p.at(i+3).val == "." && p.at(i+4).kind == tkIdent {
					switch p.at(i + 4).val {
					case "url":
						p.writeNL(t.newlines)
						p.writeRaw(jsonString(p.fileURL))
						i += 5
						expectOperand = false
						continue
					case "filename":
						p.writeNL(t.newlines)
						p.writeRaw(jsonString(p.file))
						i += 5
						expectOperand = false
						continue
					case "dirname":
						p.writeNL(t.newlines)
						p.writeRaw(jsonString(p.dir))
						i += 5
						expectOperand = false
						continue
					}
				}
				p.writeNL(t.newlines)
				p.writeRaw(fmt.Sprintf("({url:%s,filename:%s,dirname:%s})", jsonString(p.fileURL), jsonString(p.file), jsonString(p.dir)))
				i += 3
				expectOperand = false
				continue
			}
			if p.at(i+1).kind == tkPunct && p.at(i+1).val == "(" {
				p.writeNL(t.newlines)
				p.writeRaw("__pi_import")
				i++
				expectOperand = false
				continue
			}
		}

		// 8. `globalThis` / `global` free reference replacement
		if expectOperand && t.kind == tkIdent && (t.val == "globalThis" || t.val == "global") {
			p.writeSep(t)
			p.out.WriteString("__pi_globalThis")
			i++
			expectOperand = false
			continue
		}

		// 9. Object literal `{ ... }` (in operand position)
		if expectOperand && t.kind == tkPunct && t.val == "{" {
			i = p.emitObjectLiteral(i)
			expectOperand = false
			continue
		}

		// 10. Parenthesized expression / call arguments `(...)`
		if t.kind == tkPunct && t.val == "(" {
			p.emitTok(t)
			i++
			for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == ")") {
				i = p.emitExprUntil(i, ",", ")")
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					p.emitTok(p.at(i))
					i++
				}
			}
			if p.at(i).kind == tkPunct && p.at(i).val == ")" {
				p.emitTok(p.at(i))
				i++
			}
			expectOperand = false
			continue
		}

		// 11. Array literal / bracket access `[...]`
		if t.kind == tkPunct && t.val == "[" {
			p.emitTok(t)
			i++
			for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "]") {
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					p.emitTok(p.at(i))
					i++
					continue
				}
				i = p.emitExprUntil(i, ",", "]")
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					p.emitTok(p.at(i))
					i++
				}
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "]" {
				p.emitTok(p.at(i))
				i++
			}
			expectOperand = false
			continue
		}

		// 12. Template literal with `${...}` interpolations
		if t.kind == tkTemplate && t.tplHead {
			p.emitTok(t)
			i++
			for p.at(i).kind != tkEOF {
				i = p.emitExprUntil(i) // stops at tplMid or tplTail? Handle below!
				nt := p.at(i)
				if nt.kind == tkTemplate && nt.tplMid {
					p.emitTok(nt)
					i++
					continue
				}
				if nt.kind == tkTemplate && nt.tplTail {
					p.emitTok(nt)
					i++
					break
				}
				break
			}
			expectOperand = false
			continue
		}
		if t.kind == tkTemplate && (t.tplMid || t.tplTail) {
			// Ends the inner `${...}` expression!
			break
		}

		// 13. Property access `.prop` / `?.prop`: emit dot + property name verbatim
		// (never treat `obj.as` / `obj.global` / `obj.import` as keywords).
		if t.kind == tkPunct && (t.val == "." || t.val == "?.") {
			p.emitTok(t)
			i++
			if p.at(i).kind == tkIdent {
				p.emitTok(p.at(i))
				i++
				expectOperand = false
			} else {
				// `?.(` or `?.[`
				expectOperand = false
			}
			continue
		}

		// 14. Ternary `? ... : ...` — emit the middle branch cleanly so `:` inside
		// the ternary never confuses any enclosing `:` stop (like `case x ? a : b:`).
		if !expectOperand && t.kind == tkPunct && t.val == "?" {
			p.emitTok(t)
			i = p.emitExprUntil(i+1, ":")
			if p.at(i).kind == tkPunct && p.at(i).val == ":" {
				p.emitTok(p.at(i))
				i++
			}
			expectOperand = true
			continue
		}

		// 15. Arrow `=>` after single unparenthesized param `x => ...`
		if t.kind == tkPunct && t.val == "=>" {
			p.emitTok(t)
			i++
			savedAG := p.inAsyncGen
			p.inAsyncGen = false
			if p.at(i).kind == tkPunct && p.at(i).val == "{" {
				i = p.emitBlock(i)
				p.inAsyncGen = savedAG
				expectOperand = false
			} else {
				i = p.emitExprUntil(i, ",", ";", ")", "]", "}")
				p.inAsyncGen = savedAG
				expectOperand = false
			}
			continue
		}

		// Default token emission
		p.emitTok(t)
		i++
		expectOperand = tokenExpectsOperand(t, expectOperand)
	}
	return i
}

func (p *transpiler) emitObjectLiteral(i int) int {
	p.emitTok(p.at(i)) // {
	i++
	for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "}") {
		t := p.at(i)
		// Spread `...expr`
		if t.kind == tkPunct && t.val == "..." {
			p.emitTok(t)
			i = p.emitExprUntil(i+1, ",", "}")
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
			}
			continue
		}
		// Method / getter / setter / async method / generator method
		isAsync := false
		isAcc := ""
		isGen := false
		asyncTok := t
		if t.kind == tkIdent && t.val == "async" && !p.at(i+1).nlBefore && p.looksLikeObjMethodModifier(i) {
			isAsync = true
			i++
		}
		accTok := p.at(i)
		if p.at(i).kind == tkIdent && (p.at(i).val == "get" || p.at(i).val == "set") && p.looksLikeObjMethodModifier(i) {
			isAcc = p.at(i).val
			i++
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "*" {
			isGen = true
			i++
		}
		isAsyncGenMethod := isAsync && isGen
		if isAsync && !isAsyncGenMethod {
			p.emitTok(asyncTok)
		}
		if isAcc != "" {
			p.emitTok(accTok)
		}
		if isGen && !isAsyncGenMethod {
			p.writeRaw("*")
		}

		// Property / method name
		if p.at(i).kind == tkPunct && p.at(i).val == "[" {
			p.emitTok(p.at(i))
			i = p.emitExprUntil(i+1, "]")
			if p.at(i).kind == tkPunct && p.at(i).val == "]" {
				p.emitTok(p.at(i))
				i++
			}
		} else {
			keyTok := p.at(i)
			// Shorthand `{ globalThis }` or `{ global }` must expand to `{ globalThis: __pi_globalThis }`.
			if keyTok.kind == tkIdent && (keyTok.val == "globalThis" || keyTok.val == "global") &&
				!(p.at(i+1).kind == tkPunct && (p.at(i+1).val == ":" || p.at(i+1).val == "(" || p.at(i+1).val == "<")) {
				p.writeSep(keyTok)
				p.out.WriteString(keyTok.val + ":__pi_globalThis")
				i++
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					p.emitTok(p.at(i))
					i++
				}
				continue
			}
			p.emitTok(keyTok)
			i++
		}

		// Method `<T>(params): Ret { ... }`
		if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == "<" {
			if end, ok := p.skipAngleTypeArgs(i); ok && p.at(end).kind == tkPunct && p.at(end).val == "(" {
				p.writeSkippedNewlines(i, end)
				i = end
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "(" {
			savedAG := p.inAsyncGen
			p.inAsyncGen = false
			i, _ = p.emitParamList(i, false)
			if p.isTS && p.at(i).kind == tkPunct && p.at(i).val == ":" {
				end := p.skipType(i + 1)
				p.writeSkippedNewlines(i, end)
				i = end
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "{" {
				if isAsyncGenMethod {
					p.writeRaw("{return __pi_asyncGen(function*()")
					p.inAsyncGen = true
					i = p.emitBlock(i)
					p.writeRaw(",this);}")
				} else {
					i = p.emitBlock(i)
				}
			}
			p.inAsyncGen = savedAG
		} else if p.at(i).kind == tkPunct && p.at(i).val == ":" {
			p.emitTok(p.at(i))
			i = p.emitExprUntil(i+1, ",", "}")
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "," {
			p.emitTok(p.at(i))
			i++
		}
	}
	if p.at(i).kind == tkPunct && p.at(i).val == "}" {
		p.emitTok(p.at(i))
		i++
	}
	return i
}

func (p *transpiler) looksLikeObjMethodModifier(i int) bool {
	next := p.at(i + 1)
	if next.kind == tkPunct && (next.val == ":" || next.val == "," || next.val == "}" || next.val == "(") {
		return false
	}
	return next.kind == tkIdent || next.kind == tkString || next.kind == tkNumber ||
		(next.kind == tkPunct && (next.val == "[" || next.val == "*"))
}

func (p *transpiler) tryEmitGenericArrow(i int, isAsync bool) (int, bool, bool) {
	j := i
	if isAsync {
		j++
	}
	afterAngle, ok := p.skipAngleTypeArgs(j)
	if !ok || p.at(afterAngle).kind != tkPunct || p.at(afterAngle).val != "(" {
		return 0, false, false
	}
	afterParen := p.skipBalanced(afterAngle)
	k := afterParen
	if p.at(k).kind == tkPunct && p.at(k).val == ":" {
		k = p.skipType(k + 1)
	}
	if p.at(k).kind != tkPunct || p.at(k).val != "=>" || p.at(k).nlBefore {
		return 0, false, false
	}
	if isAsync {
		p.emitTok(p.at(i))
	}
	p.writeSkippedNewlines(j, afterAngle)
	endParams, _ := p.emitParamList(afterAngle, false)
	if endParams != k {
		p.writeSkippedNewlines(endParams, k)
	}
	p.emitTok(p.at(k)) // =>
	k++
	savedAG := p.inAsyncGen
	p.inAsyncGen = false
	if p.at(k).kind == tkPunct && p.at(k).val == "{" {
		end := p.emitBlock(k)
		p.inAsyncGen = savedAG
		return end, true, true
	}
	if savedAG {
		// Inside a lowered async generator, emit the arrow body with inAsyncGen=false
		// so nested `async () => await ...` keeps its own `await`.
		end := p.emitExprUntil(k, ",", ";", ")", "]", "}")
		p.inAsyncGen = savedAG
		return end, true, true
	}
	p.inAsyncGen = savedAG
	return k, false, true
}

func (p *transpiler) tryEmitParenArrow(i int, isAsync bool) (int, bool, bool) {
	parenIdx := i
	if isAsync {
		parenIdx = i + 1
	}
	afterParen := p.skipBalanced(parenIdx)
	k := afterParen
	if p.isTS && p.at(k).kind == tkPunct && p.at(k).val == ":" {
		k = p.skipType(k + 1)
	}
	if p.at(k).kind != tkPunct || p.at(k).val != "=>" || p.at(k).nlBefore {
		return 0, false, false
	}
	if isAsync {
		p.emitTok(p.at(i))
	}
	endParams, _ := p.emitParamList(parenIdx, false)
	if endParams != k {
		p.writeSkippedNewlines(endParams, k)
	}
	p.emitTok(p.at(k)) // =>
	k++
	savedAG := p.inAsyncGen
	p.inAsyncGen = false
	if p.at(k).kind == tkPunct && p.at(k).val == "{" {
		end := p.emitBlock(k)
		p.inAsyncGen = savedAG
		return end, true, true
	}
	if savedAG {
		end := p.emitExprUntil(k, ",", ";", ")", "]", "}")
		p.inAsyncGen = savedAG
		return end, true, true
	}
	p.inAsyncGen = savedAG
	return k, false, true
}

// emitUnaryExpr emits one UnaryExpression (used as the operand of `await` inside
// a lowered async generator).
func (p *transpiler) emitUnaryExpr(i int) int {
	t := p.at(i)
	// Prefix unary operators
	if t.kind == tkPunct && (t.val == "!" || t.val == "~" || t.val == "+" || t.val == "-" || t.val == "++" || t.val == "--") {
		p.emitTok(t)
		return p.emitUnaryExpr(i + 1)
	}
	if t.kind == tkIdent {
		switch t.val {
		case "typeof", "void", "delete":
			p.emitTok(t)
			return p.emitUnaryExpr(i + 1)
		case "await":
			if p.inAsyncGen {
				p.writeNL(t.newlines)
				p.writeRaw("(yield __pi_await(")
				i = p.emitUnaryExpr(i + 1)
				p.writeRaw("))")
				return i
			}
			p.emitTok(t)
			return p.emitUnaryExpr(i + 1)
		case "new":
			p.emitTok(t)
			return p.emitUnaryExpr(i + 1)
		case "function", "async":
			if t.val == "function" || (p.at(i+1).kind == tkIdent && p.at(i+1).val == "function") {
				i = p.emitFunction(i, true)
				return p.emitPostfixChain(i)
			}
		case "class":
			i = p.emitClass(i, true)
			return p.emitPostfixChain(i)
		case "import":
			if p.at(i+1).kind == tkPunct && p.at(i+1).val == "(" {
				p.writeNL(t.newlines)
				p.writeRaw("__pi_import")
				return p.emitPostfixChain(i + 1)
			}
		case "globalThis", "global":
			p.writeSep(t)
			p.out.WriteString("__pi_globalThis")
			return p.emitPostfixChain(i + 1)
		}
	}
	// Primary expression
	if t.kind == tkPunct && t.val == "(" {
		i = p.emitParenExpr(i)
		return p.emitPostfixChain(i)
	}
	if t.kind == tkPunct && t.val == "[" {
		p.emitTok(t)
		i++
		for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == "]") {
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
				continue
			}
			i = p.emitExprUntil(i, ",", "]")
			if p.at(i).kind == tkPunct && p.at(i).val == "," {
				p.emitTok(p.at(i))
				i++
			}
		}
		if p.at(i).kind == tkPunct && p.at(i).val == "]" {
			p.emitTok(p.at(i))
			i++
		}
		return p.emitPostfixChain(i)
	}
	if t.kind == tkPunct && t.val == "{" {
		i = p.emitObjectLiteral(i)
		return p.emitPostfixChain(i)
	}
	if t.kind == tkTemplate && t.tplHead {
		p.emitTok(t)
		i++
		for p.at(i).kind != tkEOF {
			i = p.emitExprUntil(i)
			nt := p.at(i)
			if nt.kind == tkTemplate && nt.tplMid {
				p.emitTok(nt)
				i++
				continue
			}
			if nt.kind == tkTemplate && nt.tplTail {
				p.emitTok(nt)
				i++
				break
			}
			break
		}
		return p.emitPostfixChain(i)
	}
	p.emitTok(t)
	return p.emitPostfixChain(i + 1)
}

func (p *transpiler) emitPostfixChain(i int) int {
	for p.at(i).kind != tkEOF {
		t := p.at(i)
		if t.kind == tkPunct && (t.val == "." || t.val == "?.") {
			p.emitTok(t)
			i++
			if p.at(i).kind == tkIdent {
				p.emitTok(p.at(i))
				i++
			}
			continue
		}
		if p.isTS && t.kind == tkPunct && t.val == "<" {
			if end, ok := p.skipAngleTypeArgs(i); ok && (p.at(end).kind == tkPunct && (p.at(end).val == "(" || p.at(end).val == "?.") || p.at(end).kind == tkTemplate) {
				p.writeSkippedNewlines(i, end)
				i = end
				continue
			}
		}
		if t.kind == tkPunct && t.val == "(" {
			p.emitTok(t)
			i++
			for p.at(i).kind != tkEOF && !(p.at(i).kind == tkPunct && p.at(i).val == ")") {
				i = p.emitExprUntil(i, ",", ")")
				if p.at(i).kind == tkPunct && p.at(i).val == "," {
					p.emitTok(p.at(i))
					i++
				}
			}
			if p.at(i).kind == tkPunct && p.at(i).val == ")" {
				p.emitTok(p.at(i))
				i++
			}
			continue
		}
		if t.kind == tkPunct && t.val == "[" {
			p.emitTok(t)
			i = p.emitExprUntil(i+1, "]")
			if p.at(i).kind == tkPunct && p.at(i).val == "]" {
				p.emitTok(p.at(i))
				i++
			}
			continue
		}
		if p.isTS && !t.nlBefore && t.kind == tkPunct && t.val == "!" {
			i++
			continue
		}
		if !t.nlBefore && t.kind == tkPunct && (t.val == "++" || t.val == "--") {
			p.emitTok(t)
			i++
			continue
		}
		break
	}
	return i
}

func canContinueExprAfterNL(t token) bool {
	if t.kind == tkPunct {
		switch t.val {
		case ".", "?.", "?", ":", "&&", "||", "??", "+", "-", "*", "/", "%", "**",
			"==", "!=", "===", "!==", "<", "<=", ">", ">=", "&", "|", "^", "<<", ">>", ">>>",
			"=", "+=", "-=", "*=", "/=", "%=", "&&=", "||=", "??=", "(", "[", ",":
			return true
		}
	}
	if t.kind == tkIdent {
		switch t.val {
		case "instanceof", "in":
			return true
		}
	}
	return false
}

func tokenExpectsOperand(t token, prev bool) bool {
	switch t.kind {
	case tkNumber, tkString, tkRegex, tkTemplate:
		return false
	case tkIdent:
		switch t.val {
		case "return", "throw", "case", "in", "of", "instanceof", "typeof",
			"void", "delete", "await", "yield", "new", "else", "do":
			return true
		}
		return false
	case tkPunct:
		switch t.val {
		case ")", "]":
			return false
		case "++", "--":
			// Prefix `++x` expects operand; postfix `x++` does not.
			return prev
		}
		return true
	}
	return false
}

// ---- TypeScript Type Skippers ----------------------------------------------

func (p *transpiler) isTypeAliasDecl(i int) bool {
	// `type Foo = ...` or `type Foo<T> = ...` (name on same line as `type`)
	if p.at(i+1).kind != tkIdent || p.at(i+1).nlBefore {
		return false
	}
	j := i + 2
	if p.at(j).kind == tkPunct && p.at(j).val == "<" {
		if end, ok := p.skipAngleTypeArgs(j); ok {
			j = end
		} else {
			return false
		}
	}
	return p.at(j).kind == tkPunct && p.at(j).val == "="
}

func (p *transpiler) skipTypeAliasDecl(i int) int {
	j := i + 2 // skip `type` `Name`
	if p.at(j).kind == tkPunct && p.at(j).val == "<" {
		if end, ok := p.skipAngleTypeArgs(j); ok {
			j = end
		}
	}
	if p.at(j).kind == tkPunct && p.at(j).val == "=" {
		j = p.skipType(j + 1)
	}
	if p.at(j).kind == tkPunct && p.at(j).val == ";" {
		j++
	}
	return j
}

func (p *transpiler) skipInterfaceDecl(i int) int {
	j := i + 2 // skip `interface` `Name`
	if p.at(j).kind == tkPunct && p.at(j).val == "<" {
		if end, ok := p.skipAngleTypeArgs(j); ok {
			j = end
		}
	}
	if p.at(j).kind == tkIdent && p.at(j).val == "extends" {
		j++
		for p.at(j).kind != tkEOF && !(p.at(j).kind == tkPunct && p.at(j).val == "{") {
			j = p.skipType(j)
			if p.at(j).kind == tkPunct && p.at(j).val == "," {
				j++
			}
		}
	}
	if p.at(j).kind == tkPunct && p.at(j).val == "{" {
		j = p.skipBalanced(j)
	}
	return j
}

func (p *transpiler) isDeclareStart(i int) bool {
	if p.at(i).kind != tkIdent {
		return false
	}
	switch p.at(i).val {
	case "const", "let", "var", "function", "async", "class", "abstract", "interface", "type", "enum", "module", "namespace", "global":
		return true
	}
	return false
}

func (p *transpiler) isAmbientNamespace(i int) bool {
	// `module "foo" { ... }` is always ambient.
	return p.at(i).val == "module" && p.at(i+1).kind == tkString
}

func (p *transpiler) skipAmbientDecl(i int) int {
	j := i
	if p.at(j).kind == tkIdent && p.at(j).val == "declare" {
		j++
	}
	if p.at(j).kind == tkIdent && p.at(j).val == "interface" {
		return p.skipInterfaceDecl(j)
	}
	if p.at(j).kind == tkIdent && p.at(j).val == "type" {
		return p.skipTypeAliasDecl(j)
	}
	// Scan until `{ ... }` block or `;` / ASI.
	for p.at(j).kind != tkEOF {
		t := p.at(j)
		if t.kind == tkPunct && t.val == ";" {
			return j + 1
		}
		if t.kind == tkPunct && t.val == "{" {
			return p.skipBalanced(j)
		}
		if t.kind == tkPunct && (t.val == "(" || t.val == "[") {
			j = p.skipBalanced(j)
			continue
		}
		if t.kind == tkPunct && t.val == ":" {
			j = p.skipType(j + 1)
			continue
		}
		j++
		if p.at(j).nlBefore && p.at(j).kind == tkIdent {
			break
		}
	}
	return j
}

func (p *transpiler) skipDecorator(i int) int {
	j := i + 1 // skip `@`
	for p.at(j).kind == tkIdent {
		j++
		if p.at(j).kind == tkPunct && p.at(j).val == "." {
			j++
			continue
		}
		break
	}
	if p.at(j).kind == tkPunct && p.at(j).val == "(" {
		j = p.skipBalanced(j)
	}
	return j
}

func (p *transpiler) skipToStmtEnd(i int) int {
	j := i
	for p.at(j).kind != tkEOF {
		t := p.at(j)
		if t.kind == tkPunct && t.val == ";" {
			return j + 1
		}
		if t.kind == tkPunct && (t.val == "{" || t.val == "(" || t.val == "[") {
			j = p.skipBalanced(j)
			continue
		}
		j++
		if p.at(j).nlBefore && !(p.at(j).kind == tkIdent && p.at(j).val == "from") {
			// Check if we already passed `from "..."` or a complete `export type { ... }`
			if p.at(j-1).kind == tkString || (p.at(j-1).kind == tkPunct && p.at(j-1).val == "}") {
				break
			}
		}
	}
	return j
}

func (p *transpiler) skipBalanced(i int) int {
	open := p.at(i).val
	closeCh := ")"
	switch open {
	case "{":
		closeCh = "}"
	case "[":
		closeCh = "]"
	}
	depth := 1
	j := i + 1
	for p.at(j).kind != tkEOF && depth > 0 {
		t := p.at(j)
		if t.kind == tkPunct {
			if t.val == open {
				depth++
			} else if t.val == closeCh {
				depth--
			}
		}
		j++
	}
	return j
}

// skipAngleTypeArgs attempts to skip balanced `<Type, ...>`.
// Handles `>>` and `>>>` closing multiple nested generic levels cleanly.
func (p *transpiler) skipAngleTypeArgs(i int) (int, bool) {
	if p.at(i).kind != tkPunct || p.at(i).val != "<" {
		return 0, false
	}
	depth := 1
	j := i + 1
	for p.at(j).kind != tkEOF && depth > 0 {
		t := p.at(j)
		if t.kind == tkPunct {
			switch t.val {
			case "<":
				depth++
				j++
				continue
			case ">":
				depth--
				j++
				continue
			case ">>":
				if depth >= 2 {
					depth -= 2
					j++
					continue
				}
				return 0, false
			case ">>>":
				if depth >= 3 {
					depth -= 3
					j++
					continue
				}
				return 0, false
			case "(", "{", "[":
				j = p.skipBalanced(j)
				continue
			case ";", ")":
				return 0, false
			case "&&", "||", "==", "!=", "===", "!==", "+=", "-=", "*=", "/=":
				return 0, false
			}
		}
		j++
	}
	if depth != 0 {
		return 0, false
	}
	return j, true
}

// skipType skips a complete TypeScript type expression starting at i.
func (p *transpiler) skipType(i int) int {
	// Leading `|` or `&` is legal in TS union/intersection types (`type X = | A | B`).
	for p.at(i).kind == tkPunct && (p.at(i).val == "|" || p.at(i).val == "&") {
		i++
	}
	i = p.skipPrimaryType(i)
	for p.at(i).kind != tkEOF {
		t := p.at(i)
		// Postfix array / indexed access: `T[]` / `T[K]` (no newline before `[` in exprs)
		if t.kind == tkPunct && t.val == "[" && !t.nlBefore {
			i = p.skipBalanced(i)
			continue
		}
		// Type predicate: `arg is Foo` (in return types)
		if t.kind == tkIdent && t.val == "is" && !t.nlBefore {
			i = p.skipType(i + 1)
			continue
		}
		// Union / intersection: `A | B`, `A & B`
		if t.kind == tkPunct && (t.val == "|" || t.val == "&") {
			i = p.skipPrimaryType(i + 1)
			continue
		}
		// Conditional type: `T extends U ? X : Y`
		if t.kind == tkIdent && t.val == "extends" && !t.nlBefore {
			i = p.skipType(i + 1)
			if p.at(i).kind == tkPunct && p.at(i).val == "?" {
				i = p.skipType(i + 1)
				if p.at(i).kind == tkPunct && p.at(i).val == ":" {
					i = p.skipType(i + 1)
				}
			}
			continue
		}
		break
	}
	return i
}

func (p *transpiler) skipPrimaryType(i int) int {
	// Prefix type operators: `readonly`, `keyof`, `typeof`, `unique`, `infer`, `asserts`, `abstract`, `new`
	for p.at(i).kind == tkIdent {
		switch p.at(i).val {
		case "readonly", "keyof", "unique", "infer", "abstract":
			i++
			continue
		case "asserts":
			i++
			if p.at(i).kind == tkIdent {
				i++
			}
			continue
		case "typeof":
			i++
			if p.at(i).kind == tkIdent && p.at(i).val == "import" && p.at(i+1).kind == tkPunct && p.at(i+1).val == "(" {
				i = p.skipBalanced(i + 1)
				for p.at(i).kind == tkPunct && p.at(i).val == "." {
					i += 2
				}
				if p.at(i).kind == tkPunct && p.at(i).val == "<" {
					if end, ok := p.skipAngleTypeArgs(i); ok {
						i = end
					}
				}
				return i
			}
			continue
		case "new":
			// Constructor type: `new <T>(...) => R`
			i++
			if p.at(i).kind == tkPunct && p.at(i).val == "<" {
				if end, ok := p.skipAngleTypeArgs(i); ok {
					i = end
				}
			}
			if p.at(i).kind == tkPunct && p.at(i).val == "(" {
				i = p.skipBalanced(i)
				if p.at(i).kind == tkPunct && p.at(i).val == "=>" {
					return p.skipType(i + 1)
				}
			}
			return i
		}
		break
	}

	t := p.at(i)
	// Generic function type `<T>(...) => R`
	if t.kind == tkPunct && t.val == "<" {
		if end, ok := p.skipAngleTypeArgs(i); ok && p.at(end).kind == tkPunct && p.at(end).val == "(" {
			j := p.skipBalanced(end)
			if p.at(j).kind == tkPunct && p.at(j).val == "=>" {
				return p.skipType(j + 1)
			}
		}
	}
	// Parenthesized type `(T)` or function type `(a: A) => R`
	if t.kind == tkPunct && t.val == "(" {
		j := p.skipBalanced(i)
		if p.at(j).kind == tkPunct && p.at(j).val == "=>" {
			return p.skipType(j + 1)
		}
		return j
	}
	// Object / mapped type `{ ... }` or tuple `[ ... ]`
	if t.kind == tkPunct && (t.val == "{" || t.val == "[") {
		return p.skipBalanced(i)
	}
	// Negative numeric literal type `-1`
	if t.kind == tkPunct && t.val == "-" && p.at(i+1).kind == tkNumber {
		return i + 2
	}
	// Literal types: string, number, template literal
	if t.kind == tkString || t.kind == tkNumber {
		return i + 1
	}
	if t.kind == tkTemplate {
		if t.tplFull {
			return i + 1
		}
		if t.tplHead {
			j := i + 1
			for p.at(j).kind != tkEOF {
				j = p.skipType(j)
				if p.at(j).kind == tkTemplate && p.at(j).tplMid {
					j++
					continue
				}
				if p.at(j).kind == tkTemplate && p.at(j).tplTail {
					return j + 1
				}
				break
			}
			return j
		}
	}
	// `import("...").Foo<T>`
	if t.kind == tkIdent && t.val == "import" && p.at(i+1).kind == tkPunct && p.at(i+1).val == "(" {
		j := p.skipBalanced(i + 1)
		for p.at(j).kind == tkPunct && p.at(j).val == "." {
			j += 2
		}
		if p.at(j).kind == tkPunct && p.at(j).val == "<" {
			if end, ok := p.skipAngleTypeArgs(j); ok {
				j = end
			}
		}
		return j
	}
	// Named type `A.B.C<T, U>`
	if t.kind == tkIdent {
		j := i + 1
		for p.at(j).kind == tkPunct && p.at(j).val == "." && p.at(j+1).kind == tkIdent {
			j += 2
		}
		if p.at(j).kind == tkPunct && p.at(j).val == "<" && !p.at(j).nlBefore {
			if end, ok := p.skipAngleTypeArgs(j); ok {
				j = end
			}
		}
		return j
	}
	return i
}
