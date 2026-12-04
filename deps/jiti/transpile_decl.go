package jiti

import (
	"fmt"
	"strings"
)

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
