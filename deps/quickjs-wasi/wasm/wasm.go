// Package wasm binds `quickjs-wasi/quickjs.wasm` default export.
package wasm

import "scriptgo/rt"

// Default holds the Wasm asset specifier (resolved at runtime when codemode loads QuickJS).
var Default rt.Value = rt.BytesFromSlice(nil, false)
