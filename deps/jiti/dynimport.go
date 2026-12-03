package jiti

import "strings"

// rewriteDynamicImport rewrites ES dynamic `import(...)` expressions into
// `__pi_import(...)` calls so goja (which does not parse dynamic import) can
// execute them. Strings, template literals, comments, regex literals,
// property accesses (`obj.import(...)`), and method definitions
// (`{ import(...) {} }` / `class { import(...) {} }`) are left untouched.
func rewriteDynamicImport(code string) string {
	if !strings.Contains(code, "import") {
		return code
	}
	var out strings.Builder
	out.Grow(len(code) + 32)
	n := len(code)
	// Template literal brace nesting stack: each entry is the brace depth
	// inside a `${...}` expression of an active template literal.
	var tplBraces []int
	prevKind := tokStart
	prevWord := ""
	i := 0
	for i < n {
		c := code[i]
		// Line comment
		if c == '/' && i+1 < n && code[i+1] == '/' {
			start := i
			i += 2
			for i < n && code[i] != '\n' {
				i++
			}
			out.WriteString(code[start:i])
			continue
		}
		// Block comment
		if c == '/' && i+1 < n && code[i+1] == '*' {
			start := i
			i += 2
			for i+1 < n && !(code[i] == '*' && code[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			out.WriteString(code[start:i])
			continue
		}
		// String literal
		if c == '\'' || c == '"' {
			start := i
			q := c
			i++
			for i < n {
				if code[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if code[i] == q {
					i++
					break
				}
				i++
			}
			out.WriteString(code[start:i])
			prevKind = tokValue
			prevWord = ""
			continue
		}
		// Template literal start or resume after `}`
		if c == '`' {
			start := i
			i++
			i, tplBraces = scanTemplateChunk(code, i, tplBraces)
			out.WriteString(code[start:i])
			if len(tplBraces) > 0 && tplBraces[len(tplBraces)-1] == 0 {
				prevKind = tokStart
			} else {
				prevKind = tokValue
			}
			prevWord = ""
			continue
		}
		// Regex literal (when `/` starts an expression rather than division)
		if c == '/' && canStartRegex(prevKind, prevWord) {
			start := i
			i++
			inClass := false
			for i < n {
				ch := code[i]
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
					for i < n && isIdentPart(code[i]) {
						i++
					}
					break
				} else if ch == '\n' {
					break
				}
				i++
			}
			out.WriteString(code[start:i])
			prevKind = tokValue
			prevWord = ""
			continue
		}
		// Braces inside template literal `${...}`
		if len(tplBraces) > 0 {
			if c == '{' {
				tplBraces[len(tplBraces)-1]++
			} else if c == '}' {
				if tplBraces[len(tplBraces)-1] == 0 {
					// End of `${...}`, continue scanning template literal.
					tplBraces = tplBraces[:len(tplBraces)-1]
					start := i
					i++
					i, tplBraces = scanTemplateChunk(code, i, tplBraces)
					out.WriteString(code[start:i])
					if len(tplBraces) > 0 && tplBraces[len(tplBraces)-1] == 0 {
						prevKind = tokStart
					} else {
						prevKind = tokValue
					}
					prevWord = ""
					continue
				}
				tplBraces[len(tplBraces)-1]--
			}
		}
		// Identifier or keyword
		if isIdentStart(c) {
			start := i
			i++
			for i < n && isIdentPart(code[i]) {
				i++
			}
			word := code[start:i]
			if word == "import" && prevKind != tokDot {
				j := skipWSAndComments(code, i)
				if j < n && code[j] == '(' && !isMethodDefParens(code, j) {
					out.WriteString("__pi_import")
					prevKind = tokIdent
					prevWord = "__pi_import"
					continue
				}
			}
			out.WriteString(word)
			prevKind = tokIdent
			prevWord = word
			continue
		}
		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			out.WriteByte(c)
			i++
			continue
		}
		// Punctuation / numbers
		out.WriteByte(c)
		switch c {
		case '.':
			prevKind = tokDot
		case ')', ']':
			prevKind = tokValue
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			prevKind = tokValue
		default:
			prevKind = tokPunct
		}
		prevWord = ""
		i++
	}
	return out.String()
}

type tokKind int

const (
	tokStart tokKind = iota
	tokPunct
	tokDot
	tokIdent
	tokValue
)

func canStartRegex(prev tokKind, word string) bool {
	switch prev {
	case tokStart, tokPunct:
		return true
	case tokIdent:
		switch word {
		case "return", "throw", "case", "in", "of", "instanceof", "typeof", "void", "delete", "await", "yield", "new", "else", "do":
			return true
		}
	}
	return false
}

func scanTemplateChunk(code string, i int, tplBraces []int) (int, []int) {
	n := len(code)
	for i < n {
		if code[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		if code[i] == '`' {
			return i + 1, tplBraces
		}
		if code[i] == '$' && i+1 < n && code[i+1] == '{' {
			return i + 2, append(tplBraces, 0)
		}
		i++
	}
	return i, tplBraces
}

func skipWSAndComments(code string, i int) int {
	n := len(code)
	for i < n {
		switch code[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '/':
			if i+1 < n && code[i+1] == '/' {
				i += 2
				for i < n && code[i] != '\n' {
					i++
				}
			} else if i+1 < n && code[i+1] == '*' {
				i += 2
				for i+1 < n && !(code[i] == '*' && code[i+1] == '/') {
					i++
				}
				if i+1 < n {
					i += 2
				}
			} else {
				return i
			}
		default:
			return i
		}
	}
	return i
}

// isMethodDefParens reports whether the `(...)` starting at openIdx is
// immediately followed by `{` (as in `{ import(x) {} }` or `class { import(x) {} }`).
func isMethodDefParens(code string, openIdx int) bool {
	n := len(code)
	depth := 0
	for i := openIdx; i < n; i++ {
		switch code[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				j := skipWSAndComments(code, i+1)
				return j < n && code[j] == '{'
			}
		case '\'', '"':
			q := code[i]
			i++
			for i < n {
				if code[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if code[i] == q {
					break
				}
				i++
			}
		}
	}
	return false
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
