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

// APIError is the shared HTTP error class matching OpenAI / Anthropic / Gemini SDK APIError shapes.
type APIError struct {
	*rt.Error
	Status    float64
	Headers   *node_fetch.Headers
	ErrorBody rt.Value
	Type      string
	Code      rt.Value
}

// NewAPIError constructs an *APIError from an HTTP response status, headers, and raw error body.
func NewAPIError(status int, hdrs http.Header, rawBody []byte) *APIError {
	msg := fmt.Sprintf("%d %s", status, http.StatusText(status))
	var parsed any
	var errType string
	var errCode rt.Value = rt.Undefined
	var errObj rt.Value = rt.Undefined

	if len(rawBody) > 0 {
		if json.Unmarshal(rawBody, &parsed) == nil {
			errObj = jsconv.ToRT(parsed)
			if m, ok := parsed.(map[string]any); ok {
				if inner, ok := m["error"].(map[string]any); ok {
					if s, ok := inner["message"].(string); ok && s != "" {
						msg = fmt.Sprintf("%d %s", status, s)
					}
					if t, ok := inner["type"].(string); ok {
						errType = t
					}
					if c, ok := inner["code"]; ok && c != nil {
						errCode = jsconv.ToRT(c)
					}
				} else if s, ok := m["message"].(string); ok && s != "" {
					msg = fmt.Sprintf("%d %s", status, s)
				}
			}
		} else {
			txt := strings.TrimSpace(string(rawBody))
			if txt != "" {
				msg = fmt.Sprintf("%d %s", status, txt)
			}
		}
	}

	e := rt.NewError(msg)
	e.Name = "APIError"
	e.Code = errCode
	fh := node_fetch.NewHeaders()
	for k, vs := range hdrs {
		for _, v := range vs {
			fh.Append(k, v)
		}
	}
	return &APIError{
		Error:     e,
		Status:    float64(status),
		Headers:   fh,
		ErrorBody: errObj,
		Type:      errType,
		Code:      errCode,
	}
}

func (e *APIError) GetField(name string) (rt.Value, bool) {
	switch name {
	case "status":
		return e.Status, true
	case "headers":
		return e.Headers, true
	case "error":
		return e.ErrorBody, true
	case "type":
		if e.Type != "" {
			return e.Type, true
		}
		return rt.Undefined, true
	case "code":
		return e.Code, true
	}
	return e.Error.GetField(name)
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
		err := ReadSSE(ctx, body, func(ev SSEEvent) bool {
			data := strings.TrimSpace(ev.Data)
			if data == "" || data == "[DONE]" {
				return data != "[DONE]"
			}
			var parsed any
			if err := json.Unmarshal([]byte(data), &parsed); err != nil {
				return true
			}
			val := jsconv.ToRT(parsed)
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
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("json marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := DefaultClient.Do(req)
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
