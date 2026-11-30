// Package undici binds `undici` dispatcher/proxy configuration to Go's net/http defaults.
package undici

import (
	"net/http"
	"sync"
	"time"

	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
	node_events "scriptgo/rt/node/events"
)

// Dispatcher is the base type for Client, Pool, and EnvHttpProxyAgent.
type Dispatcher struct {
	*node_events.EventEmitter
	Origin         string
	BodyTimeout    time.Duration
	HeadersTimeout time.Duration
}

type Client struct {
	*Dispatcher
}

type Pool struct {
	*Dispatcher
}

type EnvHttpProxyAgent struct {
	*Dispatcher
}

var (
	mu               sync.Mutex
	globalDispatcher rt.Value
)

func newDispatcher(origin rt.Value, opts rt.Value) *Dispatcher {
	return &Dispatcher{
		EventEmitter:   node_events.NewEventEmitter(),
		Origin:         rt.ToString(origin),
		BodyTimeout:    time.Duration(jsconv.IntProp(opts, "bodyTimeout", 300_000)) * time.Millisecond,
		HeadersTimeout: time.Duration(jsconv.IntProp(opts, "headersTimeout", 300_000)) * time.Millisecond,
	}
}

func NewClient(origin rt.Value, opts ...rt.Value) *Client {
	var o rt.Value
	if len(opts) > 0 {
		o = opts[0]
	}
	return &Client{Dispatcher: newDispatcher(origin, o)}
}

func NewPool(origin rt.Value, opts ...rt.Value) *Pool {
	var o rt.Value
	if len(opts) > 0 {
		o = opts[0]
	}
	return &Pool{Dispatcher: newDispatcher(origin, o)}
}

func NewEnvHttpProxyAgent(opts ...rt.Value) *EnvHttpProxyAgent {
	var o rt.Value
	if len(opts) > 0 {
		o = opts[0]
	}
	return &EnvHttpProxyAgent{Dispatcher: newDispatcher("", o)}
}

// SetGlobalDispatcher configures Go's DefaultTransport with proxy-from-env and idle timeout.
func SetGlobalDispatcher(dispatcher rt.Value) {
	mu.Lock()
	globalDispatcher = dispatcher
	mu.Unlock()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.Proxy = http.ProxyFromEnvironment
		if agent, ok := dispatcher.(*EnvHttpProxyAgent); ok && agent != nil && agent.HeadersTimeout > 0 {
			tr.ResponseHeaderTimeout = agent.HeadersTimeout
		}
	}
}

// Install is a no-op in Go where net/http already powers fetch with transparent decompression.
func Install() {}
