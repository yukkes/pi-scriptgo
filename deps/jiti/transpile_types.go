package jiti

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
