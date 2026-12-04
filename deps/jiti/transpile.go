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
