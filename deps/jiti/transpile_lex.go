package jiti

import (
	"strings"
)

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
	kind      tKind
	val       string
	nlBefore  bool // true if a newline appeared before this token
	newlines  int  // number of newlines in skipped trivia before this token
	tplHead   bool // `...${
	tplMid    bool // }...${
	tplTail   bool // }...`
	tplFull   bool // `...`
	condClose bool // ')' that closes if/while/for/with condition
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
