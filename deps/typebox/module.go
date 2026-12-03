package typebox

import (
	"sync"

	"scriptgo/rt"
)

// Module is the `typebox` module namespace object (for `import * as`).
var Module = sync.OnceValue(func() rt.Value {
	return rt.NewObject("Type", rt.Value(Type), "default", rt.Value(Type))
})
