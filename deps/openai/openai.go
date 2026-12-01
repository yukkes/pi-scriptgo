// Package openai binds the npm `openai` package (`OpenAI` default & `AzureOpenAI`)
// to a thin net/http + shared SSE adapter.
package openai

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/llmsse"
	"scriptgo/rt"
	node_fetch "scriptgo/rt/node/fetch"
)

// APIError is OpenAI.APIError.
type APIError = llmsse.APIError

type CompletionsAPI struct {
	client *Default
}

type ChatAPI struct {
	Completions *CompletionsAPI
}

type ResponsesAPI struct {
	client *Default
}

// Default implements the `OpenAI` default export class.
type Default struct {
	BaseURL           string
	APIKey            string
	DefaultHeaders    map[string]string
	defaultHeadersRaw rt.Value
	DefaultQuery      map[string]string
	IsAzure           bool
	APIVersion        string
	Deployment        string
	Chat              *ChatAPI
	Responses         *ResponsesAPI
	// Fetch is the client's `fetch` option: requests go through it.
	Fetch rt.Value
}

// AzureOpenAI extends Default with Azure OpenAI endpoint/header semantics.
type AzureOpenAI struct {
	*Default
}

// NewDefault implements `new OpenAI(clientOptions?)`.
func NewDefault(opts ...rt.Value) *Default {
	c := &Default{
		BaseURL:        "https://api.openai.com/v1",
		DefaultHeaders: map[string]string{},
		DefaultQuery:   map[string]string{},
	}
	if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
		o := opts[0]
		if u := jsconv.StringProp(o, "baseURL", ""); u != "" {
			c.BaseURL = strings.TrimRight(u, "/")
		}
		if k := jsconv.StringProp(o, "apiKey", ""); k != "" {
			c.APIKey = k
		}
		c.defaultHeadersRaw = rt.GetProp(o, "defaultHeaders")
		if f := rt.GetProp(o, "fetch"); rt.TypeOf(f) == "function" {
			c.Fetch = f
		}
		for k, v := range llmsse.ExtractHeaders(rt.GetProp(o, "defaultQuery")) {
			c.DefaultQuery[k] = v
		}
	} else {
		c.APIKey = os.Getenv("OPENAI_API_KEY")
	}
	c.Chat = &ChatAPI{Completions: &CompletionsAPI{client: c}}
	c.Responses = &ResponsesAPI{client: c}
	return c
}

// NewAzureOpenAI implements `new AzureOpenAI(clientOptions?)`.
func NewAzureOpenAI(opts ...rt.Value) *AzureOpenAI {
	c := NewDefault(opts...)
	c.IsAzure = true
	if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
		o := opts[0]
		if ep := jsconv.StringProp(o, "endpoint", ""); ep != "" {
			c.BaseURL = strings.TrimRight(ep, "/") + "/openai"
		}
		if v := jsconv.StringProp(o, "apiVersion", ""); v != "" {
			c.APIVersion = v
		}
		if d := jsconv.StringProp(o, "deployment", ""); d != "" {
			c.Deployment = d
		}
	}
	return &AzureOpenAI{Default: c}
}

func (c *Default) buildURL(path string, reqOpts rt.Value) string {
	base := strings.TrimRight(c.BaseURL, "/")
	full := base + path
	q := url.Values{}
	for k, v := range c.DefaultQuery {
		q.Set(k, v)
	}
	if c.IsAzure && c.APIVersion != "" {
		q.Set("api-version", c.APIVersion)
	}
	if reqOpts != nil && reqOpts != rt.Undefined && reqOpts != rt.Null {
		for k, v := range llmsse.ExtractHeaders(rt.GetProp(reqOpts, "query")) {
			q.Set(k, v)
		}
	}
	if encoded := q.Encode(); encoded != "" {
		if strings.Contains(full, "?") {
			full += "&" + encoded
		} else {
			full += "?" + encoded
		}
	}
	return full
}

func (c *Default) buildHeaders(reqOpts rt.Value) map[string]string {
	hdrs := map[string]string{}
	if c.APIKey != "" {
		if c.IsAzure {
			hdrs["api-key"] = c.APIKey
		} else {
			hdrs["authorization"] = "Bearer " + c.APIKey
		}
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

func (c *Default) postEndpoint(path string, params rt.Value, opts ...rt.Value) *llmsse.APIPromise {
	var reqOpts rt.Value
	if len(opts) > 0 {
		reqOpts = opts[0]
	}
	fetch := llmsse.ClientFetch(c.Fetch)
	return llmsse.NewAPIPromise(func(rawOnly bool) (*node_fetch.Response, rt.Value, error) {
		ctx, cancel := llmsse.ExtractSignalAndTimeout(reqOpts)
		hdrs := c.buildHeaders(reqOpts)
		isStream := jsconv.BoolProp(params, "stream", false)
		if isStream {
			hdrs["accept"] = "text/event-stream"
		}
		endpoint := c.buildURL(path, reqOpts)
		resp, err := llmsse.PostJSONVia(ctx, fetch, endpoint, hdrs, params, func(st int, h http.Header, raw []byte) rt.Value {
			return llmsse.NewOpenAIError(st, h, raw)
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

// Create implements `client.chat.completions.create(params, requestOptions?)`.
func (api *CompletionsAPI) Create(params rt.Value, opts ...rt.Value) *llmsse.APIPromise {
	return api.client.postEndpoint("/chat/completions", params, opts...)
}

// Create implements `client.responses.create(params, requestOptions?)`.
func (api *ResponsesAPI) Create(params rt.Value, opts ...rt.Value) *llmsse.APIPromise {
	path := "/responses"
	if api.client.IsAzure && !strings.HasSuffix(api.client.BaseURL, "/v1") && api.client.APIVersion == "" {
		path = "/v1/responses"
	}
	return api.client.postEndpoint(path, params, opts...)
}

func (api *CompletionsAPI) GetField(name string) (rt.Value, bool) {
	if name == "create" {
		return func(args ...rt.Value) rt.Value {
			var p rt.Value
			if len(args) > 0 {
				p = args[0]
			}
			return api.Create(p, args[1:]...)
		}, true
	}
	return nil, false
}
func (api *CompletionsAPI) SetField(string, rt.Value) bool { return false }
func (api *CompletionsAPI) HasMethod(name string) bool     { return name == "create" }
func (api *CompletionsAPI) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "create" {
		var p rt.Value
		if len(args) > 0 {
			p = args[0]
		}
		return api.Create(p, args[1:]...), true
	}
	return nil, false
}

func (c *ChatAPI) GetField(name string) (rt.Value, bool) {
	if name == "completions" {
		return c.Completions, true
	}
	return nil, false
}
func (c *ChatAPI) SetField(string, rt.Value) bool { return false }

func (api *ResponsesAPI) GetField(name string) (rt.Value, bool) {
	if name == "create" {
		return func(args ...rt.Value) rt.Value {
			var p rt.Value
			if len(args) > 0 {
				p = args[0]
			}
			return api.Create(p, args[1:]...)
		}, true
	}
	return nil, false
}
func (api *ResponsesAPI) SetField(string, rt.Value) bool { return false }
func (api *ResponsesAPI) HasMethod(name string) bool     { return name == "create" }
func (api *ResponsesAPI) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "create" {
		var p rt.Value
		if len(args) > 0 {
			p = args[0]
		}
		return api.Create(p, args[1:]...), true
	}
	return nil, false
}

func (c *Default) GetField(name string) (rt.Value, bool) {
	switch name {
	case "chat":
		return c.Chat, true
	case "responses":
		return c.Responses, true
	case "baseURL":
		return c.BaseURL, true
	}
	return nil, false
}
func (c *Default) SetField(string, rt.Value) bool { return false }
