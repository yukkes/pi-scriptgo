// Package properlockfile binds the npm `proper-lockfile` package to github.com/gofrs/flock.
package properlockfile

import (
	"os"
	"path/filepath"
	"sync"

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

// acquire locks target. With realpath (proper-lockfile's default) the file
// must exist and its real path is locked; without, the path is resolved as
// given and need not exist yet.
func acquire(target string, realpath bool) (func(), *rt.Error) {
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
	rel, err := acquire(file, realpathOption(opts))
	if err != nil {
		rt.Throw(err)
	}
	return rel
}

// Lock implements `lockfile.lock(file, options?)`.
func Lock(file string, opts ...rt.Value) *rt.Promise[rt.Value] {
	realpath := realpathOption(opts)
	return rt.Async(func() (rt.Value, error) {
		rel, err := acquire(file, realpath)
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
func CheckSync(file string, _ ...rt.Value) bool {
	lp := lockPath(file)
	inProcMu.Lock()
	held := inProcLocks[lp]
	inProcMu.Unlock()
	if held {
		return true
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
