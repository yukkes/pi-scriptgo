// Package anthropic binds `@anthropic-ai/sdk` to a thin net/http + shared SSE adapter.
package anthropic

import (
	"io"
	"net/http"
	"os"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/llmsse"
	"scriptgo/rt"
	node_fetch "scriptgo/rt/node/fetch"
)

// APIError is Anthropic.APIError (aliases llmsse.APIError).
type APIError = llmsse.APIError

// MessagesAPI implements `client.messages` and `client.beta.messages`.
type MessagesAPI struct {
	client *Default
	isBeta bool
}

// BetaAPI implements `client.beta`.
type BetaAPI struct {
	Messages *MessagesAPI
}

// Default implements the `Anthropic` default export class (also base class for `PiAnthropic`).
type Default struct {
	BaseURL           string
	APIKey            string
	AuthToken         string
	DefaultHeaders    map[string]string
	defaultHeadersRaw rt.Value
	Messages          *MessagesAPI
	Beta              *BetaAPI
	// Fetch is the client's `fetch` option: requests go through it.
	Fetch rt.Value
	fed   *federation
}

// NewDefault implements `new Anthropic(options?)`.
func NewDefault(opts ...rt.Value) *Default {
	c := &Default{
		BaseURL:        "https://api.anthropic.com",
		DefaultHeaders: map[string]string{},
	}
	if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
		o := opts[0]
		if u := jsconv.StringProp(o, "baseURL", ""); u != "" {
			c.BaseURL = strings.TrimRight(u, "/")
		}
		if k := rt.GetProp(o, "apiKey"); k != nil && k != rt.Undefined && k != rt.Null {
			c.APIKey = rt.ToString(k)
		}
		if t := rt.GetProp(o, "authToken"); t != nil && t != rt.Undefined && t != rt.Null {
			c.AuthToken = rt.ToString(t)
		}
		if f := rt.GetProp(o, "fetch"); rt.TypeOf(f) == "function" {
			c.Fetch = f
		}
		c.defaultHeadersRaw = rt.GetProp(o, "defaultHeaders")
		c.fed = parseFederation(rt.GetProp(o, "config"))
	} else {
		if k := os.Getenv("ANTHROPIC_API_KEY"); k != "" {
			c.APIKey = k
		}
	}
	c.Messages = &MessagesAPI{client: c, isBeta: false}
	c.Beta = &BetaAPI{Messages: &MessagesAPI{client: c, isBeta: true}}
	return c
}

// _shouldResolveDefaultCredentials is an overridable hook in @anthropic-ai/sdk (subclassed by PiAnthropic).
func (c *Default) _shouldResolveDefaultCredentials() bool { return false }

func (c *Default) buildHeaders(reqOpts rt.Value) map[string]string {
	hdrs := map[string]string{
		"anthropic-version": "2023-06-01",
		"accept":            "application/json",
	}
	if c.APIKey != "" {
		hdrs["x-api-key"] = c.APIKey
	}
	if c.AuthToken != "" {
		hdrs["authorization"] = "Bearer " + c.AuthToken
	}
	for k, v := range c.DefaultHeaders {
		hdrs[k] = v
	}
	llmsse.MergeHeaders(hdrs, c.defaultHeadersRaw)
	if reqOpts != nil && reqOpts != rt.Undefined && reqOpts != rt.Null {
		llmsse.MergeHeaders(hdrs, rt.GetProp(reqOpts, "headers"))
	}
	return hdrs
}

// Create implements `client.messages.create(body, reqOpts?)` and `client.beta.messages.create(body, reqOpts?)`.
func (m *MessagesAPI) Create(body rt.Value, opts ...rt.Value) *llmsse.APIPromise {
	var reqOpts rt.Value
	if len(opts) > 0 {
		reqOpts = opts[0]
	}
	fetch := llmsse.ClientFetch(m.client.Fetch)
	return llmsse.NewAPIPromise(func(rawOnly bool) (*node_fetch.Response, rt.Value, error) {
		ctx, cancel := llmsse.ExtractSignalAndTimeout(reqOpts)
		hdrs := m.client.buildHeaders(reqOpts)
		isStream := jsconv.BoolProp(body, "stream", false)
		if isStream {
			hdrs["accept"] = "text/event-stream"
		}
		endpoint := strings.TrimRight(m.client.BaseURL, "/") + "/v1/messages"
		if m.isBeta {
			if betas := rt.GetProp(body, "betas"); betas != nil && betas != rt.Undefined && betas != rt.Null {
				if rt.IsArray(betas) {
					n := int(rt.ToNumber(rt.GetProp(betas, "length")))
					var parts []string
					for i := 0; i < n; i++ {
						parts = append(parts, rt.ToString(rt.GetIndex(betas, float64(i))))
					}
					if len(parts) > 0 {
						if existing := hdrs["anthropic-beta"]; existing != "" {
							hdrs["anthropic-beta"] = existing + "," + strings.Join(parts, ",")
						} else {
							hdrs["anthropic-beta"] = strings.Join(parts, ",")
						}
					}
				}
			}
		}
		if m.client.fed != nil && m.client.APIKey == "" {
			token, err := m.client.fed.accessToken(ctx, fetch, m.client.BaseURL)
			if err != nil {
				cancel()
				return nil, nil, err
			}
			hdrs["authorization"] = "Bearer " + token
			addOAuthBeta(hdrs)
		}
		// const { betas, ...payload } = body
		payload := rt.SpreadObject(body)
		rt.DeleteProp(payload, "betas")
		resp, err := llmsse.PostJSONVia(ctx, fetch, endpoint, hdrs, payload, func(st int, h http.Header, raw []byte) rt.Value {
			return llmsse.NewAnthropicError(st, h, raw)
		})
		if err != nil {
			cancel()
			return nil, nil, err
		}
		if rawOnly {
			return node_fetch.FromHTTPResponse(resp), nil, nil
		}
		fetchResp := node_fetch.FromHTTPResponse(resp)
		if isStream {
			return fetchResp, llmsse.SSEJSONGenerator(ctx, resp.Body), nil
		}
		defer cancel()
		rawBytes, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		parsed, err := llmsse.ParseJSON(rawBytes)
		if err != nil {
			return nil, nil, err
		}
		return fetchResp, parsed, nil
	})
}

func (m *MessagesAPI) GetField(name string) (rt.Value, bool) {
	if name == "create" {
		return func(args ...rt.Value) rt.Value {
			var b rt.Value
			if len(args) > 0 {
				b = args[0]
			}
			return m.Create(b, args[1:]...)
		}, true
	}
	return nil, false
}
func (m *MessagesAPI) SetField(string, rt.Value) bool { return false }
func (m *MessagesAPI) HasMethod(name string) bool     { return name == "create" }
func (m *MessagesAPI) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "create" {
		var b rt.Value
		if len(args) > 0 {
			b = args[0]
		}
		return m.Create(b, args[1:]...), true
	}
	return nil, false
}

func (b *BetaAPI) GetField(name string) (rt.Value, bool) {
	if name == "messages" {
		return b.Messages, true
	}
	return nil, false
}
func (b *BetaAPI) SetField(string, rt.Value) bool { return false }

func (c *Default) GetField(name string) (rt.Value, bool) {
	switch name {
	case "messages":
		return c.Messages, true
	case "beta":
		return c.Beta, true
	case "baseURL":
		return c.BaseURL, true
	}
	return nil, false
}
func (c *Default) SetField(string, rt.Value) bool { return false }

// APIErrorGenerate is the static Anthropic.APIError.generate.
func APIErrorGenerate(status rt.Opt[float64], errVal rt.Value, message rt.Opt[string], headers rt.Value) *APIError {
	return llmsse.GenerateAnthropicError(status.V, errVal, message.OptValue(), headers)
}
