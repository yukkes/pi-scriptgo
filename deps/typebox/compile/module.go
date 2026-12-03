package compile

import (
	"sync"

	"scriptgo/rt"
)

// Module is the namespace object of typebox/compile, typebox/value and
// typebox/error, which this package implements together.
var Module = sync.OnceValue(func() rt.Value {
	return rt.NewObject("Compile", rt.Value(Compile), "Check", rt.Value(Check), "Value", rt.Value(Value))
})
