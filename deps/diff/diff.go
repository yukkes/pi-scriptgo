// Package diff binds the npm `diff` (jsdiff) package to PiG's pure-Go internal/jsdiff + unified_patch.
package diff

import (
	"strconv"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/pig/jsdiff"
	"scriptgo/rt"
)

// FILE_HEADERS_ONLY matches `diff.FILE_HEADERS_ONLY` header options constant.
var FILE_HEADERS_ONLY = func() *rt.Object {
	obj := rt.NewObject()
	obj.Put("includeIndex", false)
	obj.Put("includeUnderline", false)
	obj.Put("includeFileHeaders", true)
	return obj
}()

func changesToArray(changes []jsdiff.Change) *rt.Array[rt.Value] {
	elems := make([]rt.Value, len(changes))
	for i, c := range changes {
		obj := rt.NewObject()
		obj.Put("value", c.Value)
		obj.Put("count", float64(c.Count))
		obj.Put("added", c.Added)
		obj.Put("removed", c.Removed)
		elems[i] = obj
	}
	return rt.FromSlice(elems)
}

// DiffLines implements `diff.diffLines(oldStr, newStr, options?)`.
func DiffLines(oldStr, newStr string, _ ...rt.Value) *rt.Array[rt.Value] {
	return changesToArray(jsdiff.DiffLines(oldStr, newStr))
}

// DiffWords implements `diff.diffWords(oldStr, newStr, options?)`.
func DiffWords(oldStr, newStr string, _ ...rt.Value) *rt.Array[rt.Value] {
	return changesToArray(jsdiff.DiffWords(oldStr, newStr))
}

func extractContext(opts rt.Value) int {
	return jsconv.IntProp(opts, "context", 4)
}

func extractHeaderFlags(headerOpts rt.Value) (includeIndex, includeUnderline, includeFileHeaders bool) {
	if headerOpts == nil || headerOpts == rt.Undefined || headerOpts == rt.Null {
		return true, true, true
	}
	return jsconv.BoolProp(headerOpts, "includeIndex", false),
		jsconv.BoolProp(headerOpts, "includeUnderline", false),
		jsconv.BoolProp(headerOpts, "includeFileHeaders", true)
}

func hunkToObject(h patchHunk) *rt.Object {
	obj := rt.NewObject()
	obj.Put("oldStart", float64(h.oldStart))
	obj.Put("oldLines", float64(h.oldLines))
	obj.Put("newStart", float64(h.newStart))
	obj.Put("newLines", float64(h.newLines))
	obj.Put("lines", rt.FromSlice(append([]string(nil), h.lines...)))
	return obj
}

// StructuredPatch implements `diff.structuredPatch(oldFileName, newFileName, oldStr, newStr, oldHeader?, newHeader?, options?)`.
func StructuredPatch(oldFileName, newFileName, oldStr, newStr string, rest ...rt.Value) *rt.Object {
	var oldHeader, newHeader rt.Value = rt.Undefined, rt.Undefined
	var opts rt.Value = rt.Undefined
	if len(rest) > 0 {
		oldHeader = rest[0]
	}
	if len(rest) > 1 {
		newHeader = rest[1]
	}
	if len(rest) > 2 {
		opts = rest[2]
	}
	ctx := extractContext(opts)
	d := jsdiff.DiffLineRuns(oldStr, newStr)
	hunks := diffLinesResultToPatch(d, ctx)
	hElems := make([]rt.Value, len(hunks))
	for i, h := range hunks {
		hElems[i] = hunkToObject(h)
	}
	res := rt.NewObject()
	res.Put("oldFileName", oldFileName)
	res.Put("newFileName", newFileName)
	if s, ok := jsconv.StringOpt(oldHeader); ok {
		res.Put("oldHeader", s)
	} else {
		res.Put("oldHeader", rt.Undefined)
	}
	if s, ok := jsconv.StringOpt(newHeader); ok {
		res.Put("newHeader", s)
	} else {
		res.Put("newHeader", rt.Undefined)
	}
	res.Put("hunks", rt.FromSlice(hElems))
	return res
}

// FormatPatch implements `diff.formatPatch(patch, headerOptions?)`.
func FormatPatch(patch rt.Value, rest ...rt.Value) string {
	if patch == nil || patch == rt.Undefined || patch == rt.Null {
		return ""
	}
	if rt.IsArray(patch) {
		n := int(rt.ToNumber(rt.GetProp(patch, "length")))
		var parts []string
		for i := 0; i < n; i++ {
			parts = append(parts, FormatPatch(rt.GetIndex(patch, float64(i)), rest...))
		}
		return strings.Join(parts, "\n")
	}
	var headerOpts rt.Value = rt.Undefined
	if len(rest) > 0 {
		headerOpts = rest[0]
	}
	includeIndex, includeUnderline, includeFileHeaders := extractHeaderFlags(headerOpts)
	oldFile := jsconv.StringProp(patch, "oldFileName", "")
	newFile := jsconv.StringProp(patch, "newFileName", "")
	oldHeader := jsconv.StringProp(patch, "oldHeader", "")
	newHeader := jsconv.StringProp(patch, "newHeader", "")

	var b strings.Builder
	if includeIndex && oldFile == newFile {
		b.WriteString("Index: ")
		b.WriteString(oldFile)
		b.WriteByte('\n')
	}
	if includeUnderline {
		b.WriteString("===================================================================\n")
	}
	if includeFileHeaders {
		b.WriteString("--- ")
		b.WriteString(oldFile)
		if oldHeader != "" {
			b.WriteByte('\t')
			b.WriteString(oldHeader)
		}
		b.WriteByte('\n')
		b.WriteString("+++ ")
		b.WriteString(newFile)
		if newHeader != "" {
			b.WriteByte('\t')
			b.WriteString(newHeader)
		}
		b.WriteByte('\n')
	}

	hunksVal := rt.GetProp(patch, "hunks")
	if hunksVal != nil && hunksVal != rt.Undefined && hunksVal != rt.Null {
		n := int(rt.ToNumber(rt.GetProp(hunksVal, "length")))
		for i := 0; i < n; i++ {
			h := rt.GetIndex(hunksVal, float64(i))
			oldStart := jsconv.IntProp(h, "oldStart", 0)
			oldLines := jsconv.IntProp(h, "oldLines", 0)
			newStart := jsconv.IntProp(h, "newStart", 0)
			newLines := jsconv.IntProp(h, "newLines", 0)
			if oldLines == 0 {
				oldStart--
			}
			if newLines == 0 {
				newStart--
			}
			b.WriteString("@@ -")
			b.WriteString(strconv.Itoa(oldStart))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(oldLines))
			b.WriteString(" +")
			b.WriteString(strconv.Itoa(newStart))
			b.WriteByte(',')
			b.WriteString(strconv.Itoa(newLines))
			b.WriteString(" @@\n")
			linesVal := rt.GetProp(h, "lines")
			if linesVal != nil && linesVal != rt.Undefined && linesVal != rt.Null {
				ln := int(rt.ToNumber(rt.GetProp(linesVal, "length")))
				for j := 0; j < ln; j++ {
					b.WriteString(rt.ToString(rt.GetIndex(linesVal, float64(j))))
					b.WriteByte('\n')
				}
			}
		}
	}
	return b.String()
}

// CreateTwoFilesPatch implements `diff.createTwoFilesPatch(...)`.
func CreateTwoFilesPatch(oldFileName, newFileName, oldStr, newStr string, rest ...rt.Value) string {
	var opts rt.Value = rt.Undefined
	if len(rest) > 2 {
		opts = rest[2]
	}
	patch := StructuredPatch(oldFileName, newFileName, oldStr, newStr, rest...)
	var headerOpts rt.Value = rt.Undefined
	if opts != nil && opts != rt.Undefined && opts != rt.Null {
		ho := rt.GetProp(opts, "headerOptions")
		if ho != nil && ho != rt.Undefined && ho != rt.Null {
			headerOpts = ho
		}
	}
	return FormatPatch(patch, headerOpts)
}
