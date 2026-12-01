// Package googlegenai binds `@google/genai` (`GoogleGenAI` + enums) to a thin net/http + shared SSE adapter.
package googlegenai

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"pi-scriptgo/deps/jsconv"
	"pi-scriptgo/deps/llmsse"
	"scriptgo/rt"
)

// Enum constants matching @google/genai.
var (
	ThinkingLevel = func() *rt.Object {
		o := rt.NewObject()
		for _, k := range []string{"THINKING_LEVEL_UNSPECIFIED", "MINIMAL", "LOW", "MEDIUM", "HIGH", "XHIGH"} {
			o.Put(k, k)
		}
		return o
	}()

	FunctionCallingConfigMode = func() *rt.Object {
		o := rt.NewObject()
		for _, k := range []string{"MODE_UNSPECIFIED", "AUTO", "ANY", "NONE", "VALIDATED"} {
			o.Put(k, k)
		}
		return o
	}()

	ResourceScope = func() *rt.Object {
		o := rt.NewObject()
		o.Put("COLLECTION", "COLLECTION")
		return o
	}()

	FinishReason = func() *rt.Object {
		o := rt.NewObject()
		for _, k := range []string{
			"FINISH_REASON_UNSPECIFIED", "STOP", "MAX_TOKENS", "SAFETY", "RECITATION",
			"LANGUAGE", "OTHER", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII",
			"MALFORMED_FUNCTION_CALL", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT",
			"IMAGE_RECITATION", "IMAGE_OTHER", "UNEXPECTED_TOOL_CALL",
			"TOO_MANY_TOOL_CALLS", "NO_IMAGE", "MISSING_THOUGHT_SIGNATURE",
			"MALFORMED_RESPONSE", "CONTINUATION", "ESCALATION",
			"PUP_LIMITED_DISABLED", "MODEL_ARMOR",
		} {
			o.Put(k, k)
		}
		return o
	}()
)

type ModelsAPI struct {
	client *GoogleGenAI
}

// GoogleGenAI implements the `@google/genai` client.
type GoogleGenAI struct {
	APIKey     string
	VertexAI   bool
	Project    string
	Location   string
	BaseURL    string
	APIVersion string
	Headers    map[string]string
	Models     *ModelsAPI
	// Fetch is httpOptions.fetch: requests go through it.
	Fetch rt.Value
}

// NewGoogleGenAI implements `new GoogleGenAI(options?)`.
func NewGoogleGenAI(opts ...rt.Value) *GoogleGenAI {
	c := &GoogleGenAI{
		APIVersion: "v1beta",
		Headers:    map[string]string{},
	}
	if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
		o := opts[0]
		c.APIKey = jsconv.StringProp(o, "apiKey", "")
		c.VertexAI = jsconv.BoolProp(o, "vertexai", false)
		c.Project = jsconv.StringProp(o, "project", "")
		c.Location = jsconv.StringProp(o, "location", "")
		if v := rt.GetProp(o, "apiVersion"); !rt.IsNullish(v) {
			c.APIVersion = rt.ToString(v)
		}
		if ho := rt.GetProp(o, "httpOptions"); ho != nil && ho != rt.Undefined && ho != rt.Null {
			if u := jsconv.StringProp(ho, "baseUrl", ""); u != "" {
				c.BaseURL = strings.TrimRight(u, "/")
			}
			if v := rt.GetProp(ho, "apiVersion"); !rt.IsNullish(v) {
				c.APIVersion = rt.ToString(v) // "" when baseUrl carries the version
			}
			for k, v := range llmsse.ExtractHeaders(rt.GetProp(ho, "headers")) {
				c.Headers[k] = v
			}
			if f := rt.GetProp(ho, "fetch"); rt.TypeOf(f) == "function" {
				c.Fetch = f
			}
		}
	}
	if c.VertexAI && c.APIVersion == "v1beta" {
		c.APIVersion = "v1"
	}
	c.Models = &ModelsAPI{client: c}
	return c
}

// GenerateContentStream implements `client.models.generateContentStream(params)`.
func (m *ModelsAPI) GenerateContentStream(params rt.Value) *rt.Promise[*rt.AsyncGenerator[rt.Value]] {
	fetch := llmsse.ClientFetch(m.client.Fetch)
	return rt.Async(func() (*rt.AsyncGenerator[rt.Value], error) {
		cfg := rt.GetProp(params, "config")
		var sig rt.Value = rt.Undefined
		if !rt.IsNullish(cfg) {
			sig = rt.GetProp(cfg, "abortSignal")
		}
		ctx, cancel := llmsse.ExtractSignalAndTimeout(rt.NewObject("signal", sig))

		model := jsconv.StringProp(params, "model", "")
		modelPath := model
		if !strings.HasPrefix(modelPath, "models/") && !strings.HasPrefix(modelPath, "publishers/") {
			if m.client.VertexAI {
				modelPath = "publishers/google/models/" + modelPath
			} else {
				modelPath = "models/" + modelPath
			}
		}

		var endpoint string
		if m.client.BaseURL != "" {
			prefix := m.client.BaseURL
			if m.client.APIVersion != "" {
				prefix += "/" + m.client.APIVersion
			}
			endpoint = fmt.Sprintf("%s/%s:streamGenerateContent?alt=sse", prefix, modelPath)
		} else if m.client.VertexAI {
			loc := m.client.Location
			if loc == "" {
				loc = "us-central1"
			}
			host := fmt.Sprintf("https://%s-aiplatform.googleapis.com", loc)
			if loc == "global" {
				host = "https://aiplatform.googleapis.com"
			}
			endpoint = fmt.Sprintf("%s/%s/projects/%s/locations/%s/%s:streamGenerateContent?alt=sse",
				host, m.client.APIVersion, url.PathEscape(m.client.Project), url.PathEscape(loc), modelPath)
		} else {
			endpoint = fmt.Sprintf("https://generativelanguage.googleapis.com/%s/%s:streamGenerateContent?alt=sse",
				m.client.APIVersion, modelPath)
		}

		hdrs := map[string]string{
			"accept": "text/event-stream",
		}
		for k, v := range m.client.Headers {
			hdrs[k] = v
		}
		if m.client.APIKey != "" {
			hdrs["x-goog-api-key"] = m.client.APIKey
		}

		// generateContentParametersToMldev: contents, then the request-level
		// fields of the config in the SDK's order, then generationConfig;
		// fields the Developer API does not take (abortSignal,
		// automaticContinuation, ...) are not sent.
		body := rt.NewObject()
		if contents := rt.GetProp(params, "contents"); !rt.IsNullish(contents) {
			body.Put("contents", mapList(tContents(contents), contentToMldev))
		}
		if !rt.IsNullish(cfg) {
			genCfg := rt.NewObject()
			for _, k := range []string{"serviceTier", "systemInstruction", "temperature", "topP", "topK", "candidateCount",
				"maxOutputTokens", "stopSequences", "responseLogprobs", "logprobs", "presencePenalty", "frequencyPenalty",
				"seed", "responseMimeType", "responseSchema", "responseJsonSchema", "safetySettings", "tools", "toolConfig",
				"labels", "cachedContent", "responseModalities", "mediaResolution", "speechConfig", "thinkingConfig",
				"audioTranscriptionConfig", "imageConfig", "enableEnhancedCivicAnswers", "continuationToken", "store"} {
				v := rt.GetProp(cfg, k)
				if rt.IsNullish(v) {
					continue
				}
				switch k {
				case "systemInstruction":
					body.Put(k, contentToMldev(tContent(v)))
				case "tools":
					body.Put(k, mapList(v, toolToMldev))
				case "toolConfig":
					body.Put(k, toolConfigToMldev(v))
				case "serviceTier", "safetySettings", "labels", "cachedContent", "continuationToken", "store":
					body.Put(k, v)
				default:
					genCfg.Put(k, v)
				}
			}
			body.Put("generationConfig", genCfg)
		}
		resp, err := llmsse.PostJSONVia(ctx, fetch, endpoint, hdrs, body, func(st int, h http.Header, raw []byte) rt.Value {
			return llmsse.NewGoogleError(st, h, raw)
		})
		if err != nil {
			cancel()
			return nil, err
		}
		return llmsse.SSEJSONGenerator(ctx, resp.Body), nil
	})
}

func (m *ModelsAPI) GetField(name string) (rt.Value, bool) {
	if name == "generateContentStream" {
		return func(p rt.Value) rt.Value { return m.GenerateContentStream(p) }, true
	}
	return nil, false
}
func (m *ModelsAPI) SetField(string, rt.Value) bool { return false }
func (m *ModelsAPI) HasMethod(name string) bool     { return name == "generateContentStream" }
func (m *ModelsAPI) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "generateContentStream" {
		var p rt.Value
		if len(args) > 0 {
			p = args[0]
		}
		return m.GenerateContentStream(p), true
	}
	return nil, false
}

func (c *GoogleGenAI) GetField(name string) (rt.Value, bool) {
	if name == "models" {
		return c.Models, true
	}
	return nil, false
}
func (c *GoogleGenAI) SetField(string, rt.Value) bool { return false }

// tContent is the SDK's ContentUnion normalization: a Content (an object
// with a parts array) passes through, anything else becomes a user turn.
func tContent(v rt.Value) rt.Value {
	if _, ok := v.(string); !ok && rt.IsArray(rt.GetProp(v, "parts")) {
		return v
	}
	return rt.NewObject("role", "user", "parts", tParts(v))
}

func tParts(v rt.Value) *rt.Array[rt.Value] {
	if rt.IsArray(v) {
		var out []rt.Value
		for _, p := range rt.IterValues(v) {
			out = append(out, tPart(p))
		}
		return rt.NewArray(out...)
	}
	return rt.NewArray(tPart(v))
}

func tPart(v rt.Value) rt.Value {
	if s, ok := v.(string); ok {
		return rt.NewObject("text", s)
	}
	return v
}

// The SDK rebuilds each request object field by field (the *ToMldev
// converters), so the JSON it sends has their key order, not the caller's.

// pick copies the non-nullish fields of v in the given order, converting
// those that have a converter.
func pick(v rt.Value, keys []string, conv map[string]func(rt.Value) rt.Value) *rt.Object {
	out := rt.NewObject()
	for _, k := range keys {
		x := rt.GetProp(v, k)
		if rt.IsNullish(x) {
			continue
		}
		if f := conv[k]; f != nil {
			x = f(x)
		}
		out.Put(k, x)
	}
	return out
}

func mapList(v rt.Value, f func(rt.Value) rt.Value) rt.Value {
	if !rt.IsArray(v) {
		return v
	}
	var out []rt.Value
	for _, x := range rt.IterValues(v) {
		out = append(out, f(x))
	}
	return rt.NewArray(out...)
}

func tContents(v rt.Value) rt.Value {
	if rt.IsArray(v) {
		return v
	}
	return rt.NewArray(tContent(v))
}

func contentToMldev(v rt.Value) rt.Value {
	return pick(v, []string{"parts", "role"}, map[string]func(rt.Value) rt.Value{
		"parts": func(x rt.Value) rt.Value { return mapList(x, partToMldev) },
	})
}

func partToMldev(v rt.Value) rt.Value {
	return pick(v, []string{"mediaResolution", "toolCall", "toolResponse", "audioTranscription", "codeExecutionResult",
		"executableCode", "fileData", "functionCall", "functionResponse", "inlineData", "text", "thought",
		"thoughtSignature", "videoMetadata", "partMetadata", "mediaProcessing", "speechMetadata"},
		map[string]func(rt.Value) rt.Value{
			"functionCall": func(x rt.Value) rt.Value { return pick(x, []string{"args", "id", "name"}, nil) },
		})
}

func toolToMldev(v rt.Value) rt.Value {
	return pick(v, []string{"googleMaps", "mcpServers", "codeExecution", "computerUse", "functionDeclarations",
		"googleSearch", "googleSearchRetrieval", "urlContext", "fileSearch"}, nil)
}

func toolConfigToMldev(v rt.Value) rt.Value {
	return pick(v, []string{"functionCallingConfig", "retrievalConfig", "includeServerSideToolInvocations"},
		map[string]func(rt.Value) rt.Value{
			"functionCallingConfig": func(x rt.Value) rt.Value {
				return pick(x, []string{"allowedFunctionNames", "mode"}, nil)
			},
		})
}
