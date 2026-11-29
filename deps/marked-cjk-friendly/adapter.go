// Package markedcjkfriendly binds npm package "marked-cjk-friendly" (0.1.2).
// PiG's marked lexer includes the CJK-friendly emStrong rules directly
// (deps/marked/pig_cjk.go), so Default() returns a marker extension object.
package markedcjkfriendly

import "scriptgo/rt"

func Default() rt.Value {
	return rt.NewObject("tokenizer", rt.NewObject("emStrong", func(*rt.Array[rt.Value]) rt.Value { return rt.Undefined }))
}
