package jiti

import (
	"fmt"
)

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
