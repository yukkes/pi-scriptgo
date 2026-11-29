// Package lovelymermaid binds the npm `lovely-mermaid` package to PiG's pure-Go internal/mermaid.
package lovelymermaid

import (
	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/pig/mermaid"
	"scriptgo/rt"
)

// Render implements `lovely-mermaid`'s `render(src)`.
func Render(src string) rt.Value {
	art, ok := mermaid.Render(src)
	if !ok {
		return rt.Null
	}
	obj := rt.NewObject()
	obj.Put("plain", rt.FromSlice(append([]string(nil), art.Plain...)))

	styledRows := make([]rt.Value, len(art.Styled))
	for i, row := range art.Styled {
		rElems := make([]rt.Value, len(row))
		for j, sp := range row {
			so := rt.NewObject()
			so.Put("text", sp.Text)
			so.Put("role", string(sp.Role))
			if len(sp.Classes) > 0 {
				so.Put("classes", rt.FromSlice(append([]string(nil), sp.Classes...)))
			}
			if sp.Href != nil {
				so.Put("href", *sp.Href)
			}
			rElems[j] = so
		}
		styledRows[i] = rt.FromSlice(rElems)
	}
	obj.Put("styled", rt.FromSlice(styledRows))
	obj.Put("width", float64(art.Width))

	classDefs := rt.NewObject()
	for name, props := range art.ClassDefs {
		po := rt.NewObject()
		for k, v := range props {
			po.Put(k, v)
		}
		classDefs.Put(name, po)
	}
	obj.Put("classDefs", classDefs)
	obj.Put("warnings", rt.FromSlice(append([]string(nil), art.Warnings...)))
	return obj
}

// ToAnsi implements `lovely-mermaid`'s `toAnsi(art, theme?)`.
func ToAnsi(artVal rt.Value, themeArgs ...rt.Value) *rt.Array[string] {
	art := mermaid.Art{}
	if artVal != nil && artVal != rt.Undefined && artVal != rt.Null {
		art.Width = jsconv.IntProp(artVal, "width", 0)
		plainVal := rt.GetProp(artVal, "plain")
		if plainVal != nil && plainVal != rt.Undefined && plainVal != rt.Null {
			n := int(rt.ToNumber(rt.GetProp(plainVal, "length")))
			art.Plain = make([]string, n)
			for i := 0; i < n; i++ {
				art.Plain[i] = rt.ToString(rt.GetIndex(plainVal, float64(i)))
			}
		}
		styledVal := rt.GetProp(artVal, "styled")
		if styledVal != nil && styledVal != rt.Undefined && styledVal != rt.Null {
			rn := int(rt.ToNumber(rt.GetProp(styledVal, "length")))
			art.Styled = make([][]mermaid.Span, rn)
			for i := 0; i < rn; i++ {
				rowVal := rt.GetIndex(styledVal, float64(i))
				sn := int(rt.ToNumber(rt.GetProp(rowVal, "length")))
				row := make([]mermaid.Span, sn)
				for j := 0; j < sn; j++ {
					spVal := rt.GetIndex(rowVal, float64(j))
					sp := mermaid.Span{
						Text: jsconv.StringProp(spVal, "text", ""),
						Role: mermaid.Role(jsconv.StringProp(spVal, "role", "")),
					}
					clsVal := rt.GetProp(spVal, "classes")
					if clsVal != nil && clsVal != rt.Undefined && clsVal != rt.Null {
						cn := int(rt.ToNumber(rt.GetProp(clsVal, "length")))
						sp.Classes = make([]string, cn)
						for k := 0; k < cn; k++ {
							sp.Classes[k] = rt.ToString(rt.GetIndex(clsVal, float64(k)))
						}
					}
					hrefVal := rt.GetProp(spVal, "href")
					if s, ok := jsconv.StringOpt(hrefVal); ok {
						sp.Href = &s
					}
					row[j] = sp
				}
				art.Styled[i] = row
			}
		}
		cdVal := rt.GetProp(artVal, "classDefs")
		if cdVal != nil && cdVal != rt.Undefined && cdVal != rt.Null {
			keys := rt.ObjectKeysAny(cdVal)
			if len(keys) > 0 {
				art.ClassDefs = make(map[string]map[string]string, len(keys))
				for _, k := range keys {
					entry := rt.GetProp(cdVal, k)
					ekeys := rt.ObjectKeysAny(entry)
					m := make(map[string]string, len(ekeys))
					for _, ek := range ekeys {
						m[ek] = rt.ToString(rt.GetProp(entry, ek))
					}
					art.ClassDefs[k] = m
				}
			}
		}
	}

	var theme mermaid.AnsiTheme
	if len(themeArgs) > 0 && themeArgs[0] != nil && themeArgs[0] != rt.Undefined && themeArgs[0] != rt.Null {
		tv := themeArgs[0]
		theme = mermaid.AnsiTheme{}
		for _, role := range []mermaid.Role{
			mermaid.RoleBorder, mermaid.RoleText, mermaid.RoleEdge,
			mermaid.RoleEdgeLabel, mermaid.RoleTitle, mermaid.RoleNone,
		} {
			v := rt.GetProp(tv, string(role))
			if s, ok := jsconv.StringOpt(v); ok {
				theme[role] = s
			}
		}
	}
	return rt.FromSlice(mermaid.ToAnsi(art, theme))
}
