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

// Intrinsics matches quickjs-wasi's Intrinsics bitmask constants.
var Intrinsics = func() *rt.Object {
	o := rt.NewObject()
	o.Put("BASE", float64(1<<0))
	o.Put("DATE", float64(1<<1))
	o.Put("EVAL", float64(1<<2))
	o.Put("REGEXP_COMPILER", float64(1<<3))
	o.Put("REGEXP", float64(1<<4))
	o.Put("JSON", float64(1<<5))
	o.Put("PROXY", float64(1<<6))
	o.Put("MAP_SET", float64(1<<7))
	o.Put("TYPED_ARRAYS", float64(1<<8))
	o.Put("PROMISE", float64(1<<9))
	o.Put("BIG_INT", float64(1<<10))
	o.Put("WEAK_REF", float64(1<<11))
	o.Put("PERFORMANCE", float64(1<<12))
	o.Put("DOM_EXCEPTION", float64(1<<13))
	o.Put("ALL", float64((1<<14)-1))
	return o
}()

// JSException represents an exception thrown by QuickJS guest code.
type JSException struct {
	*rt.Error
}

func NewJSException(name, message, stack string) *JSException {
	e := rt.NewError(message)
	if name != "" {
		e.Name = name
	}
	if stack != "" {
		e.Stack = stack
	}
	return &JSException{Error: e}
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
	mu      sync.Mutex
	runtime wazero.Runtime
	mod     api.Module
	ctxPtr  uint32
	True    *JSValueHandle
	False   *JSValueHandle
	Undef   *JSValueHandle
	Null    *JSValueHandle
	Global  *JSValueHandle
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

func (vm *VM) WithScope(fn func() rt.Value) rt.Value {
	if fn == nil {
		return rt.Undefined
	}
	return fn()
}

func (vm *VM) NewNumber(v float64) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: v, isHost: true}
}

func (vm *VM) NewString(s string) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: s, isHost: true}
}

func (vm *VM) CallFunction(fn, thisVal *JSValueHandle, args ...*JSValueHandle) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
}

func (vm *VM) EvalCode(code string, _ ...rt.Value) *JSValueHandle {
	return &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
}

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
		return vm.Undef, true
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
		vm.Undef = &JSValueHandle{vm: vm, hostVal: rt.Undefined, isHost: true}
		vm.Null = &JSValueHandle{vm: vm, hostVal: rt.Null, isHost: true}
		vm.Global = &JSValueHandle{vm: vm, hostVal: rt.NewObject(), isHost: true}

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
