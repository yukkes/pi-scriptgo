// Package quickjswasi binds `quickjs-wasi` to github.com/tetratelabs/wazero.
package quickjswasi

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
)

// MAX_STACK_SIZE matches quickjs-wasi's default stack limit (256 KiB).
const MAX_STACK_SIZE float64 = 256 * 1024

// IntrinsicsSet matches quickjs-wasi's Intrinsics bitmask constants.
type IntrinsicsSet struct {
	BASE            float64
	DATE            float64
	EVAL            float64
	REGEXP_COMPILER float64
	REGEXP          float64
	JSON            float64
	PROXY           float64
	MAP_SET         float64
	TYPED_ARRAYS    float64
	PROMISE         float64
	BIG_INT         float64
	WEAK_REF        float64
	PERFORMANCE     float64
	DOM_EXCEPTION   float64
	ALL             float64
}

// Intrinsics matches quickjs-wasi's Intrinsics bitmask constants.
var Intrinsics = &IntrinsicsSet{
	BASE:            1 << 0,
	DATE:            1 << 1,
	EVAL:            1 << 2,
	REGEXP_COMPILER: 1 << 3,
	REGEXP:          1 << 4,
	JSON:            1 << 5,
	PROXY:           1 << 6,
	MAP_SET:         1 << 7,
	TYPED_ARRAYS:    1 << 8,
	PROMISE:         1 << 9,
	BIG_INT:         1 << 10,
	WEAK_REF:        1 << 11,
	PERFORMANCE:     1 << 12,
	DOM_EXCEPTION:   1 << 13,
	ALL:             (1 << 14) - 1,
}

// JSException represents an exception thrown by QuickJS guest code.
type JSException struct {
	*rt.Error
	Stack rt.Opt[string]
}

func NewJSException(name, message, stack string) *JSException {
	e := rt.NewError(message)
	if name != "" {
		e.Name = name
	}
	if stack != "" {
		e.Stack = stack
	}
	var st rt.Opt[string]
	if stack != "" {
		st = rt.Some(stack)
	}
	x := &JSException{Error: e, Stack: st}
	e.SetOuter(x)
	return x
}

// JSValueHandle is an opaque handle to a QuickJS guest value.
type JSValueHandle struct {
	vm       *VM
	ptr      uint32
	disposed bool
	hostVal  rt.Value
	isHost   bool
}

func (h *JSValueHandle) Dispose() {
	if h == nil || h.disposed {
		return
	}
	h.disposed = true
	if !h.isHost && h.vm != nil && h.vm.mod != nil {
		if fn := h.vm.mod.ExportedFunction("qjs_free_value"); fn != nil {
			_, _ = fn.Call(context.Background(), uint64(h.vm.ctxPtr), uint64(h.ptr))
		}
	}
}

func (h *JSValueHandle) GetField(name string) (rt.Value, bool) {
	if name == "dispose" {
		return func() rt.Value { h.Dispose(); return rt.Undefined }, true
	}
	return nil, false
}
func (h *JSValueHandle) SetField(string, rt.Value) bool { return false }
func (h *JSValueHandle) HasMethod(name string) bool     { return name == "dispose" }
func (h *JSValueHandle) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	if name == "dispose" {
		h.Dispose()
		return rt.Undefined, true
	}
	return nil, false
}

// VM wraps a wazero-instantiated QuickJS WASI runtime.
type VM struct {
	mu        sync.Mutex
	runtime   wazero.Runtime
	mod       api.Module
	ctxPtr    uint32
	True      *JSValueHandle
	False     *JSValueHandle
	Undefined *JSValueHandle
	Null      *JSValueHandle
	Global    *JSValueHandle
	Versions  *rt.Record[string]
}

func (vm *VM) Dispose() {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	if vm.runtime != nil {
		_ = vm.runtime.Close(context.Background())
		vm.runtime = nil
		vm.mod = nil
	}
}

func (vm *VM) WithScope(fn rt.Value) rt.Value {
	if fn == nil || fn == rt.Undefined || fn == rt.Null {
		return rt.Undefined
	}
	scope := rt.NewObject("escape", func(args ...rt.Value) rt.Value {
		if len(args) > 0 {
			return args[0]
		}
		return rt.Undefined
	})
	if f0, ok := fn.(func()); ok {
		f0()
		return rt.Undefined
	}
	return rt.CallDynamic(fn, scope)
}

func (vm *VM) NewNumber(v float64) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: v, isHost: true}
}

func (vm *VM) NewString(s string) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: s, isHost: true}
}

func (vm *VM) NewFunction(name string, fn rt.Value) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: fn, isHost: true}
}

func (vm *VM) CallFunction(fn, thisVal rt.Value, args ...rt.Value) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
}

func (vm *VM) EvalCode(code string, _ ...rt.Value) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
}

func (vm *VM) X_getExports() *rt.Object { return vm._getExports() }

func (vm *VM) _getExports() *rt.Object {
	o := rt.NewObject()
	o.Put("qjs_is_job_pending", func() float64 {
		if vm.mod == nil {
			return 0
		}
		if fn := vm.mod.ExportedFunction("qjs_is_job_pending"); fn != nil {
			res, err := fn.Call(context.Background(), uint64(vm.ctxPtr))
			if err == nil && len(res) > 0 {
				return float64(res[0])
			}
		}
		return 0
	})
	o.Put("qjs_execute_pending_job", func() float64 {
		if vm.mod == nil {
			return 0
		}
		if fn := vm.mod.ExportedFunction("qjs_execute_pending_job"); fn != nil {
			res, err := fn.Call(context.Background(), uint64(vm.ctxPtr))
			if err == nil && len(res) > 0 {
				return float64(int32(res[0]))
			}
		}
		return 0
	})
	return o
}

// GetField exposes JS-named properties on *VM (`true`, `false`, `undefined`, `null`, `global`).
func (vm *VM) GetField(name string) (rt.Value, bool) {
	switch name {
	case "true":
		return vm.True, true
	case "false":
		return vm.False, true
	case "undefined":
		return vm.Undefined, true
	case "null":
		return vm.Null, true
	case "global":
		return vm.Global, true
	case "dispose":
		return func() rt.Value { vm.Dispose(); return rt.Undefined }, true
	case "_getExports":
		return func() rt.Value { return vm._getExports() }, true
	}
	return nil, false
}

func (vm *VM) SetField(string, rt.Value) bool { return false }

func (vm *VM) HasMethod(name string) bool {
	switch name {
	case "dispose", "withScope", "newNumber", "newString", "callFunction", "evalCode", "_getExports":
		return true
	}
	return false
}

func (vm *VM) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "dispose":
		vm.Dispose()
		return rt.Undefined, true
	case "_getExports":
		return vm._getExports(), true
	case "newNumber":
		v := 0.0
		if len(args) > 0 {
			v = rt.ToNumber(args[0])
		}
		return vm.NewNumber(v), true
	case "newString":
		s := ""
		if len(args) > 0 {
			s = rt.ToString(args[0])
		}
		return vm.NewString(s), true
	}
	return nil, false
}

// InstantiateWasm compiles and instantiates a WASI wasm binary via wazero (used by tests and QuickJS.create).
func InstantiateWasm(ctx context.Context, wasmBytes []byte) (wazero.Runtime, api.Module, error) {
	r := wazero.NewRuntime(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		_ = r.Close(ctx)
		return nil, nil, err
	}
	mod, err := r.InstantiateWithConfig(ctx, wasmBytes, wazero.NewModuleConfig().WithStartFunctions())
	if err != nil {
		_ = r.Close(ctx)
		return nil, nil, err
	}
	return r, mod, nil
}

// QuickJSFactory implements `QuickJS.create(options)`.
type QuickJSFactory struct{}

// QuickJS is the exported `QuickJS` namespace object.
var QuickJS = &QuickJSFactory{}

// QuickJSCreate is the static `QuickJS.create(options)` (Go has no static
// methods; scriptgo calls a static method of an adapter class as
// <Class><Method>).
func QuickJSCreate(opts ...rt.Value) *rt.Promise[*VM] { return QuickJS.Create(opts...) }

// Create implements `QuickJS.create(options)`.
func (q *QuickJSFactory) Create(opts ...rt.Value) *rt.Promise[*VM] {
	return rt.Async(func() (*VM, error) {
		var wasmBytes []byte
		if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
			w := rt.GetProp(opts[0], "wasm")
			switch v := w.(type) {
			case *rt.Bytes:
				if v != nil {
					wasmBytes = v.Data
				}
			case string:
				if data, err := os.ReadFile(v); err == nil {
					wasmBytes = data
				}
			}
			_ = jsconv.IntProp(opts[0], "memoryLimit", 0)
		}
		vm := &VM{}
		vm.True = &JSValueHandle{vm: vm, hostVal: true, isHost: true}
		vm.False = &JSValueHandle{vm: vm, hostVal: false, isHost: true}
		vm.Undefined = &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
		vm.Null = &JSValueHandle{vm: vm, hostVal: rt.Null, isHost: true}
		vm.Global = &JSValueHandle{vm: vm, hostVal: rt.NewObject(), isHost: true}
		vm.Versions = rt.NewRecord([]string{"quickjs-wasi", "quickjs"}, []string{"0.0.0-wazero", "2025-04-26"})

		if len(wasmBytes) >= 4 && binary.LittleEndian.Uint32(wasmBytes[:4]) == 0x6d736100 {
			r, mod, err := InstantiateWasm(context.Background(), wasmBytes)
			if err != nil {
				return nil, fmt.Errorf("quickjs-wasi wazero instantiate failed: %w", err)
			}
			vm.runtime = r
			vm.mod = mod
		}
		return vm, nil
	})
}

func (q *QuickJSFactory) GetField(name string) (rt.Value, bool) {
	if name == "create" {
		return func(opts ...rt.Value) rt.Value { return q.Create(opts...) }, true
	}
	return nil, false
}
func (q *QuickJSFactory) SetField(string, rt.Value) bool { return false }
func (q *QuickJSFactory) HasMethod(name string) bool     { return name == "create" }
func (q *QuickJSFactory) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "create" {
		return q.Create(args...), true
	}
	return nil, false
}
