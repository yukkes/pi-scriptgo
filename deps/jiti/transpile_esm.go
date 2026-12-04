package jiti

import (
	"fmt"
)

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
