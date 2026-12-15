// Package llmsse provides a shared thin net/http client and W3C Server-Sent Events
// (SSE) parser used by the custom Anthropic, OpenAI, and Google GenAI adapters
// (matching PiG's zero-SDK net/http + SSE architecture).
package llmsse

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"pi-scriptgo/deps/jsconv"
	"scriptgo/rt"
	node_fetch "scriptgo/rt/node/fetch"
)

// DefaultClient matches PiG's net/http transport defaults (10s dial timeout, env proxy).
var DefaultClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

// APIError is the HTTP error each SDK shim throws. Its message and
// properties follow the SDK it stands in for (see NewOpenAIError,
// NewAnthropicError, NewGoogleError), so provider code that inspects
// status, error, code or type sees what the real SDK would give it.
type APIError struct {
	*rt.Error
	Status float64
	props  *rt.Object
}

// NewAPIError is NewOpenAIError (kept for callers without a flavor).
func NewAPIError(status int, hdrs http.Header, rawBody []byte) *APIError {
	return NewOpenAIError(status, hdrs, rawBody)
}

func fetchHeaders(hdrs http.Header) *node_fetch.Headers {
	fh := node_fetch.NewHeaders()
	for k, vs := range hdrs {
		for _, v := range vs {
			fh.Append(k, v)
		}
	}
	return fh
}

// safeJSON is the SDKs' safeJSON: JSON.parse, or undefined when it fails.
func safeJSON(text string) (v rt.Value) {
	defer func() {
		if recover() != nil {
			v = rt.Undefined
		}
	}()
	return rt.JSONParse(text)
}

// makeMessage is APIError.makeMessage of the OpenAI and Anthropic SDKs.
func makeMessage(status int, errVal rt.Value, message rt.Value) string {
	var msg string
	if !rt.IsNullish(errVal) && rt.Truthy(rt.GetProp(errVal, "message")) {
		m := rt.GetProp(errVal, "message")
		if s, ok := m.(string); ok {
			msg = s
		} else {
			msg = rt.ToString(rt.JSONStringify(m))
		}
	} else if rt.Truthy(errVal) {
		msg = rt.ToString(rt.JSONStringify(errVal))
	} else if !rt.IsNullish(message) {
		msg = rt.ToString(message)
	}
	switch {
	case status != 0 && msg != "":
		return fmt.Sprintf("%d %s", status, msg)
	case status != 0:
		return fmt.Sprintf("%d status code (no body)", status)
	case msg != "":
		return msg
	}
	return "(no status code or body)"
}

func propOrUndefined(v rt.Value, name string) rt.Value {
	if rt.IsNullish(v) {
		return rt.Undefined
	}
	if _, ok := v.(*rt.Object); !ok {
		return rt.Undefined
	}
	return rt.GetProp(v, name)
}

func headerOrNull(h http.Header, name string) rt.Value {
	if vs, ok := h[http.CanonicalHeaderKey(name)]; ok && len(vs) > 0 {
		return strings.Join(vs, ", ")
	}
	return rt.Null
}

// NewOpenAIError is APIError.generate of the openai SDK for an HTTP error
// response: error is the body's "error" member.
func NewOpenAIError(status int, hdrs http.Header, rawBody []byte) *APIError {
	errText := string(rawBody)
	errJSON := safeJSON(errText)
	var errMessage rt.Value = rt.Undefined
	if !rt.Truthy(errJSON) {
		errMessage = errText
	}
	// makeStatusError: a JSON object body without an `error` member is the
	// error itself.
	if rt.TypeOf(errJSON) == "object" && !rt.IsNullish(errJSON) && rt.IsNullish(propOrUndefined(errJSON, "error")) {
		errJSON = rt.NewObject("error", errJSON)
	}
	errVal := propOrUndefined(errJSON, "error")
	e := rt.NewError(makeMessage(status, errVal, errMessage))
	a := &APIError{Error: e, Status: float64(status), props: rt.NewObject(
		"status", float64(status),
		"headers", fetchHeaders(hdrs),
		"requestID", headerOrNull(hdrs, "x-request-id"),
		"error", errVal,
		"code", propOrUndefined(errVal, "code"),
		"param", propOrUndefined(errVal, "param"),
		"type", propOrUndefined(errVal, "type"),
	)}
	e.SetOuter(a)
	return a
}

// NewAnthropicError is APIError.generate of the Anthropic SDK: error is the
// whole parsed body and type its error.type.
func NewAnthropicError(status int, hdrs http.Header, rawBody []byte) *APIError {
	errText := string(rawBody)
	errJSON := safeJSON(errText)
	var errMessage rt.Value = rt.Undefined
	if !rt.Truthy(errJSON) {
		errMessage = errText
	}
	var typ rt.Value = rt.Null
	if t := propOrUndefined(propOrUndefined(errJSON, "error"), "type"); !rt.IsNullish(t) {
		typ = t
	}
	e := rt.NewError(makeMessage(status, errJSON, errMessage))
	a := &APIError{Error: e, Status: float64(status), props: rt.NewObject(
		"status", float64(status),
		"headers", fetchHeaders(hdrs),
		"requestID", headerOrNull(hdrs, "request-id"),
		"workspaceID", headerOrNull(hdrs, "anthropic-workspace-id"),
		"error", errJSON,
		"type", typ,
	)}
	e.SetOuter(a)
	return a
}

// NewGoogleError is throwErrorIfNotOK of @google/genai: an ApiError whose
// message is the JSON error body (a non-JSON body is wrapped first).
func NewGoogleError(status int, hdrs http.Header, rawBody []byte) *APIError {
	var body rt.Value
	if strings.Contains(hdrs.Get("Content-Type"), "application/json") {
		body = safeJSON(string(rawBody))
	} else {
		body = rt.NewObject("error", rt.NewObject(
			"message", string(rawBody),
			"code", float64(status),
			"status", http.StatusText(status),
		))
	}
	e := rt.NewError(rt.ToString(rt.JSONStringify(body)))
	e.Name = "ApiError"
	a := &APIError{Error: e, Status: float64(status), props: rt.NewObject("status", float64(status))}
	e.SetOuter(a)
	return a
}

func (e *APIError) GetField(name string) (rt.Value, bool) {
	if e.props != nil && e.props.Has(name) {
		return e.props.Get(name), true
	}
	return e.Error.GetField(name)
}

func (e *APIError) SetField(name string, v rt.Value) bool {
	if e.props != nil && e.props.Has(name) {
		e.props.Put(name, v)
		return true
	}
	return e.Error.SetField(name, v)
}

// SSEEvent holds one decoded Server-Sent Event frame.
type SSEEvent struct {
	Event string
	Data  string
	ID    string
}

// ReadSSE reads W3C Server-Sent Events from r until EOF, context cancellation, or callback returning false.
func ReadSSE(ctx context.Context, r io.Reader, onEvent func(SSEEvent) bool) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var eventName, id string
	var dataLines []string

	flush := func() bool {
		if len(dataLines) == 0 && eventName == "" {
			return true
		}
		ev := SSEEvent{
			Event: eventName,
			Data:  strings.Join(dataLines, "\n"),
			ID:    id,
		}
		eventName = ""
		dataLines = dataLines[:0]
		return onEvent(ev)
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if !flush() {
					return nil
				}
			} else if !strings.HasPrefix(line, ":") {
				field, value, hasColon := strings.Cut(line, ":")
				if hasColon && strings.HasPrefix(value, " ") {
					value = value[1:]
				}
				switch field {
				case "event":
					eventName = value
				case "data":
					dataLines = append(dataLines, value)
				case "id":
					if !strings.ContainsRune(value, 0) {
						id = value
					}
				}
			}
		}
		if err == io.EOF {
			flush()
			return nil
		}
	}
}

// SSEJSONGenerator streams parsed JSON SSE data frames as a scriptgo AsyncGenerator.
// It stops cleanly on `data: [DONE]` or EOF and closes body on exit/break.
func SSEJSONGenerator(ctx context.Context, body io.ReadCloser) *rt.AsyncGenerator[rt.Value] {
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		defer body.Close()
		// Network reads happen off the JS thread, like Node's socket reads, so
		// timers and other tasks keep running while the response streams.
		err := ReadSSE(ctx, asyncReader{body}, func(ev SSEEvent) bool {
			data := strings.TrimSpace(ev.Data)
			if data == "" || data == "[DONE]" {
				return data != "[DONE]"
			}
			val, err := ParseJSON([]byte(data))
			if err != nil {
				return true
			}
			if obj, ok := val.(*rt.Object); ok && ev.Event != "" {
				if obj.Get("type") == rt.Undefined {
					obj.Put("type", ev.Event)
				}
			}
			yield(val)
			return true
		})
		if err != nil && ctx.Err() == nil {
			rt.Throw(rt.NewError("SSE stream error: " + err.Error()))
		}
	})
}

// asyncReader reads from r off the JS thread, suspending the calling async
// goroutine (which must hold the JS token) until the read completes.
type asyncReader struct{ r io.Reader }

type readResult struct {
	n   int
	err error
}

func (a asyncReader) Read(p []byte) (int, error) {
	res := rt.Await(rt.Async(func() (readResult, error) {
		n, err := a.r.Read(p)
		return readResult{n, err}, nil
	}))
	return res.n, res.err
}

// ParseJSON is JSON.parse of an SDK response body: objects keep the key
// order of the text, as in JavaScript.
func ParseJSON(raw []byte) (v rt.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			v, err = nil, fmt.Errorf("invalid JSON: %v", r)
		}
	}()
	return rt.JSONParse(string(raw)), nil
}

// ExtractHeaders copies string headers from a JS object/*rt.Record/*rt.Object into a map.
func ExtractHeaders(v rt.Value) map[string]string {
	out := map[string]string{}
	if v == nil || v == rt.Undefined || v == rt.Null {
		return out
	}
	for _, k := range rt.ObjectKeysAny(v) {
		val := rt.GetProp(v, k)
		if val == nil || val == rt.Undefined || val == rt.Null {
			continue
		}
		out[k] = rt.ToString(val)
	}
	return out
}

// ExtractSignalAndTimeout extracts context + AbortSignal/timeout from requestOptions.
func ExtractSignalAndTimeout(reqOpts rt.Value) (context.Context, context.CancelFunc) {
	ctx := context.Background()
	if reqOpts != nil && reqOpts != rt.Undefined && reqOpts != rt.Null {
		if sig := rt.GetProp(reqOpts, "signal"); sig != nil && sig != rt.Undefined && sig != rt.Null {
			if as, ok := sig.(*rt.AbortSignal); ok && as != nil {
				ctx = as.Context()
			}
		}
		if ms := jsconv.IntProp(reqOpts, "timeout", 0); ms > 0 {
			return context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
		}
	}
	return ctx, func() {}
}

// PostJSON sends a POST request with JSON body and headers, returning the live *http.Response
// or an *APIError wrapped in *rt.Thrown on non-2xx responses.
func PostJSON(ctx context.Context, url string, headers map[string]string, body any, wrapErr func(int, http.Header, []byte) rt.Value) (*http.Response, error) {
	return PostJSONVia(ctx, nil, url, headers, body, wrapErr)
}

// PostJSONVia is PostJSON through fetch, a JS fetch function the SDK was
// given (`new OpenAI({ fetch })`), when it is not nil. It is called on the
// JS thread; this goroutine waits for its response.
func PostJSONVia(ctx context.Context, fetch rt.Value, url string, headers map[string]string, body any, wrapErr func(int, http.Header, []byte) rt.Value) (*http.Response, error) {
	// A JS value is sent as JSON.stringify sends it: keys in insertion
	// order, as the SDKs do. Go maps (built here) are marshalled.
	var raw []byte
	var err error
	switch b := body.(type) {
	case []byte:
		raw = b
	case map[string]any, []any:
		if raw, err = json.Marshal(b); err != nil {
			return nil, fmt.Errorf("json marshal request: %w", err)
		}
	default:
		raw = []byte(rt.ToString(rt.JSONStringify(b)))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	var resp *http.Response
	if fetch != nil {
		resp, err = callFetch(ctx, fetch, url, req.Header, string(raw))
	} else {
		resp, err = DefaultClient.Do(req)
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var jsErr rt.Value
		if wrapErr != nil {
			jsErr = wrapErr(resp.StatusCode, resp.Header, errBody)
		} else {
			jsErr = NewAPIError(resp.StatusCode, resp.Header, errBody)
		}
		return nil, &rt.Thrown{Value: jsErr}
	}
	return resp, nil
}

// APIPromise mimics Anthropic/OpenAI SDK's APIPromise: supports `.asResponse()`, `.withResponse()`,
// and direct awaiting / `.then(...)`.
type APIPromise struct {
	exec func(rawOnly bool) (*node_fetch.Response, rt.Value, error)
}

func NewAPIPromise(exec func(rawOnly bool) (*node_fetch.Response, rt.Value, error)) *APIPromise {
	return &APIPromise{exec: exec}
}

// AsResponse returns a Promise resolving to the raw Fetch *Response (body unparsed for SSE).
func (p *APIPromise) AsResponse() *rt.Promise[*node_fetch.Response] {
	return rt.Async(func() (*node_fetch.Response, error) {
		resp, _, err := p.exec(true)
		return resp, err
	})
}

// WithResponse returns a Promise resolving to `{ data, response }`.
func (p *APIPromise) WithResponse() *rt.Promise[*rt.Object] {
	return rt.Async(func() (*rt.Object, error) {
		resp, data, err := p.exec(false)
		if err != nil {
			return nil, err
		}
		obj := rt.NewObject()
		obj.Put("data", data)
		obj.Put("response", resp)
		return obj, nil
	})
}

// Promise returns a Promise resolving directly to `data`.
func (p *APIPromise) Promise() *rt.Promise[rt.Value] {
	return rt.Async(func() (rt.Value, error) {
		_, data, err := p.exec(false)
		return data, err
	})
}

func (p *APIPromise) Then(onFulfilled rt.Value, onRejected ...rt.Value) *rt.Promise[rt.Value] {
	return rt.RunAsync(func() rt.Value {
		var res rt.Value
		var caught any
		hasErr := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if th, ok := r.(*rt.Thrown); ok {
						caught = th.Value
						hasErr = true
						return
					}
					panic(r)
				}
			}()
			res = rt.Await(p.Promise())
		}()
		if hasErr {
			if len(onRejected) > 0 && !rt.IsNullish(onRejected[0]) {
				return rt.CallDynamic(onRejected[0], caught)
			}
			rt.Throw(caught)
		}
		if !rt.IsNullish(onFulfilled) {
			return rt.CallDynamic(onFulfilled, res)
		}
		return res
	})
}

func (p *APIPromise) Catch(onRejected rt.Value) *rt.Promise[rt.Value] {
	return p.Then(rt.Undefined, onRejected)
}

func (p *APIPromise) GetField(name string) (rt.Value, bool) {
	switch name {
	case "asResponse":
		return func() rt.Value { return p.AsResponse() }, true
	case "withResponse":
		return func() rt.Value { return p.WithResponse() }, true
	case "then":
		return func(args ...rt.Value) rt.Value {
			var f rt.Value
			if len(args) > 0 {
				f = args[0]
			}
			return p.Then(f, args[1:]...)
		}, true
	case "catch":
		return func(args ...rt.Value) rt.Value {
			var f rt.Value
			if len(args) > 0 {
				f = args[0]
			}
			return p.Catch(f)
		}, true
	}
	return nil, false
}
func (p *APIPromise) SetField(string, rt.Value) bool { return false }
func (p *APIPromise) HasMethod(name string) bool {
	return name == "asResponse" || name == "withResponse" || name == "then" || name == "catch"
}
func (p *APIPromise) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "asResponse":
		return p.AsResponse(), true
	case "withResponse":
		return p.WithResponse(), true
	case "then":
		var f rt.Value
		if len(args) > 0 {
			f = args[0]
		}
		return p.Then(f, args[1:]...), true
	case "catch":
		var f rt.Value
		if len(args) > 0 {
			f = args[0]
		}
		return p.Catch(f), true
	}
	return nil, false
}

func callFetch(ctx context.Context, fetch rt.Value, url string, h http.Header, body string) (*http.Response, error) {
	type result struct {
		resp *http.Response
		err  error
	}
	ch := make(chan result, 1)
	rt.Post(func() {
		hdrs := rt.NewObject()
		for k := range h {
			hdrs.Put(strings.ToLower(k), h.Get(k))
		}
		init := rt.NewObject("method", "POST", "headers", hdrs, "body", body)
		rt.RunAsyncVoid(func() {
			rt.Try(func() {
				v := rt.AwaitValue(rt.CallDynamic(fetch, url, init))
				r, ok := v.(*node_fetch.Response)
				if !ok {
					ch <- result{err: &rt.Thrown{Value: rt.NewTypeError("fetch did not return a Response")}}
					return
				}
				ch <- result{resp: r.ToHTTPResponse()}
			}, func(e rt.Value) { ch <- result{err: &rt.Thrown{Value: e}} }, nil)
		})
	})
	select {
	case r := <-ch:
		return r.resp, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ClientFetch is the fetch function an SDK request goes through: the
// client's `fetch` option, else a globalThis.fetch a program (or a test's
// vi.spyOn / vi.stubGlobal) put there; nil for Go's HTTP client. Called on
// the JS thread, when the request is made.
func ClientFetch(option rt.Value) rt.Value {
	if option != nil && !node_fetch.IsNativeFetch(option) {
		return option
	}
	if f := node_fetch.StubbedFetch(); f != nil {
		return f
	}
	return nil
}

// GenerateAnthropicError is the Anthropic SDK's static APIError.generate for
// an error body a program already holds.
func GenerateAnthropicError(status float64, errVal, message, headers rt.Value) *APIError {
	hdrs := http.Header{}
	if h, ok := headers.(*node_fetch.Headers); ok {
		hdrs = h.HTTPHeader()
	} else if !rt.IsNullish(headers) {
		hdrs = node_fetch.NewHeaders(headers).HTTPHeader()
	}
	var typ rt.Value = rt.Null
	if t := propOrUndefined(propOrUndefined(errVal, "error"), "type"); !rt.IsNullish(t) {
		typ = t
	}
	e := rt.NewError(makeMessage(int(status), errVal, message))
	return &APIError{Error: e, Status: status, props: rt.NewObject(
		"status", status,
		"headers", fetchHeaders(hdrs),
		"requestID", headerOrNull(hdrs, "request-id"),
		"workspaceID", headerOrNull(hdrs, "anthropic-workspace-id"),
		"error", errVal,
		"type", typ,
	)}
}

// MergeHeaders applies JS header options to hdrs as the SDKs' buildHeaders
// does: names are case-insensitive (stored lower-cased), a null value
// removes the header (a default the caller suppresses), undefined is skipped.
func MergeHeaders(hdrs map[string]string, v rt.Value) {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return
	}
	for _, k := range rt.ObjectKeysAny(v) {
		val := rt.GetProp(v, k)
		lk := strings.ToLower(k)
		for old := range hdrs {
			if strings.ToLower(old) == lk {
				delete(hdrs, old)
			}
		}
		if val == rt.Null {
			continue
		}
		if val == nil || val == rt.Undefined {
			continue
		}
		hdrs[lk] = rt.ToString(val)
	}
}
