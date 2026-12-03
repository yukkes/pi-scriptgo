// Package properlockfile binds the npm `proper-lockfile` package to github.com/gofrs/flock.
package properlockfile

import (
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"scriptgo/rt"
)

var (
	inProcMu    sync.Mutex
	inProcLocks = map[string]bool{}
)

func lockPath(target string) string {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		resolved, _ = filepath.Abs(target)
	}
	return resolved + ".lock"
}

func makeErr(code, msg string) *rt.Error {
	e := rt.NewError(msg)
	e.Code = code
	return e
}

// realpathOption is options.realpath (default true).
func realpathOption(opts []rt.Value) bool {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return true
	}
	v := rt.GetProp(opts[0], "realpath")
	return rt.IsNullish(v) || rt.Truthy(v)
}

// staleOption is options.stale in milliseconds (proper-lockfile default: 10000).
func staleOption(opts []rt.Value) time.Duration {
	ms := 10000.0
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if v := rt.GetProp(opts[0], "stale"); !rt.IsNullish(v) {
			if n := rt.ToNumber(v); n > 0 {
				ms = n
			}
		}
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// acquire locks target. With realpath (proper-lockfile's default) the file
// must exist and its real path is locked; without, the path is resolved as
// given and need not exist yet.
func acquire(target string, realpath bool, stale time.Duration) (func(), *rt.Error) {
	var lp string
	if realpath {
		if _, err := os.Stat(target); err != nil {
			if os.IsNotExist(err) {
				return nil, makeErr("ENOENT", "ENOENT: no such file or directory, lstat '"+target+"'")
			}
			return nil, makeErr("EACCES", err.Error())
		}
		lp = lockPath(target)
	} else {
		abs, _ := filepath.Abs(target)
		lp = abs + ".lock"
	}
	inProcMu.Lock()
	if inProcLocks[lp] {
		inProcMu.Unlock()
		return nil, makeErr("ELOCKED", "Lock file is already being held")
	}
	// proper-lockfile on Node uses a directory as the lock entry and considers
	// an existing lock directory stale once its mtime exceeds options.stale.
	if info, statErr := os.Stat(lp); statErr == nil && info.IsDir() {
		if time.Since(info.ModTime()) <= stale {
			inProcMu.Unlock()
			return nil, makeErr("ELOCKED", "Lock file is already being held")
		}
		if rmErr := os.RemoveAll(lp); rmErr != nil {
			inProcMu.Unlock()
			return nil, makeErr("EACCES", rmErr.Error())
		}
	}
	fl := flock.New(lp)
	locked, err := fl.TryLock()
	if err != nil {
		inProcMu.Unlock()
		return nil, makeErr("EACCES", err.Error())
	}
	if !locked {
		inProcMu.Unlock()
		return nil, makeErr("ELOCKED", "Lock file is already being held")
	}
	inProcLocks[lp] = true
	inProcMu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			inProcMu.Lock()
			delete(inProcLocks, lp)
			_ = fl.Unlock()
			_ = os.Remove(lp)
			inProcMu.Unlock()
		})
	}
	return release, nil
}

// LockSync implements `lockfile.lockSync(file, options?)`.
func LockSync(file string, opts ...rt.Value) func() {
	rel, err := acquire(file, realpathOption(opts), staleOption(opts))
	if err != nil {
		rt.Throw(err)
	}
	return rel
}

// Lock implements `lockfile.lock(file, options?)`.
func Lock(file string, opts ...rt.Value) *rt.Promise[rt.Value] {
	realpath := realpathOption(opts)
	stale := staleOption(opts)
	retry := retryOption(opts)
	return rt.Async(func() (rt.Value, error) {
		rel, err := acquire(file, realpath, stale)
		// A lock another holder has is tried again, as proper-lockfile does
		// with its retries option.
		for attempt := 0; err != nil && err.Code == "ELOCKED" && attempt < retry.retries; attempt++ {
			time.Sleep(retry.delay(attempt))
			rel, err = acquire(file, realpath, stale)
		}
		if err != nil {
			return nil, &rt.Thrown{Value: err}
		}
		asyncRelease := func() *rt.Promise[rt.Void] {
			return rt.AsyncVoid(func() error {
				rel()
				return nil
			})
		}
		return asyncRelease, nil
	})
}

// CheckSync implements `lockfile.checkSync(file, options?)`.
func CheckSync(file string, opts ...rt.Value) bool {
	lp := lockPath(file)
	inProcMu.Lock()
	held := inProcLocks[lp]
	inProcMu.Unlock()
	if held {
		return true
	}
	if info, err := os.Stat(lp); err == nil && info.IsDir() {
		return time.Since(info.ModTime()) <= staleOption(opts)
	}
	fl := flock.New(lp)
	ok, err := fl.TryLock()
	if err != nil || !ok {
		return true
	}
	_ = fl.Unlock()
	_ = os.Remove(lp)
	return false
}

// Check implements `lockfile.check(file, options?)`.
func Check(file string, opts ...rt.Value) *rt.Promise[bool] {
	return rt.Async(func() (bool, error) {
		return CheckSync(file, opts...), nil
	})
}

// UnlockSync implements `lockfile.unlockSync(file, options?)`.
func UnlockSync(file string, _ ...rt.Value) {
	lp := lockPath(file)
	inProcMu.Lock()
	delete(inProcLocks, lp)
	_ = os.Remove(lp)
	inProcMu.Unlock()
}

// Unlock implements `lockfile.unlock(file, options?)`.
func Unlock(file string, opts ...rt.Value) *rt.Promise[rt.Void] {
	return rt.AsyncVoid(func() error {
		UnlockSync(file, opts...)
		return nil
	})
}

// Default exposes the default export object for dynamic access.
var Default = func() *rt.Object {
	o := rt.NewObject()
	o.Put("lockSync", LockSync)
	o.Put("lock", Lock)
	o.Put("checkSync", CheckSync)
	o.Put("check", Check)
	o.Put("unlockSync", UnlockSync)
	o.Put("unlock", Unlock)
	return o
}()

// retryPolicy is proper-lockfile's retries option (the retry package's):
// a count, or {retries, factor, minTimeout, maxTimeout}.
type retryPolicy struct {
	retries          int
	factor           float64
	minTimeout, maxT float64
}

func (r retryPolicy) delay(attempt int) time.Duration {
	ms := r.minTimeout * math.Pow(r.factor, float64(attempt))
	if r.maxT > 0 && ms > r.maxT {
		ms = r.maxT
	}
	return time.Duration(ms * float64(time.Millisecond))
}

func retryOption(opts []rt.Value) retryPolicy {
	p := retryPolicy{factor: 2, minTimeout: 1000, maxT: math.Inf(1)}
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return p
	}
	v := rt.GetProp(opts[0], "retries")
	switch {
	case rt.IsNullish(v):
	case rt.TypeOf(v) == "number":
		p.retries = int(rt.ToNumber(v))
	default:
		num := func(name string, def float64) float64 {
			if x := rt.GetProp(v, name); !rt.IsNullish(x) {
				return rt.ToNumber(x)
			}
			return def
		}
		p.retries = int(num("retries", 10))
		p.factor = num("factor", 2)
		p.minTimeout = num("minTimeout", 1000)
		p.maxT = num("maxTimeout", math.Inf(1))
	}
	return p
}
