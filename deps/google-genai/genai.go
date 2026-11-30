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
	ThinkingLevel = struct {
		THINKING_LEVEL_UNSPECIFIED string
		MINIMAL                    string
		LOW                        string
		MEDIUM                     string
		HIGH                       string
		XHIGH                      string
	}{
		THINKING_LEVEL_UNSPECIFIED: "THINKING_LEVEL_UNSPECIFIED",
		MINIMAL:                    "MINIMAL",
		LOW:                        "LOW",
		MEDIUM:                     "MEDIUM",
		HIGH:                       "HIGH",
		XHIGH:                      "XHIGH",
	}

	FunctionCallingConfigMode = struct {
		MODE_UNSPECIFIED string
		AUTO             string
		ANY              string
		NONE             string
		VALIDATED        string
	}{
		MODE_UNSPECIFIED: "MODE_UNSPECIFIED",
		AUTO:             "AUTO",
		ANY:              "ANY",
		NONE:             "NONE",
		VALIDATED:        "VALIDATED",
	}

	ResourceScope = struct {
		COLLECTION string
	}{
		COLLECTION: "COLLECTION",
	}

	FinishReason = struct {
		FINISH_REASON_UNSPECIFIED string
		STOP                      string
		MAX_TOKENS                string
		SAFETY                    string
		RECITATION                string
		LANGUAGE                  string
		OTHER                     string
		BLOCKLIST                 string
		PROHIBITED_CONTENT        string
		SPII                      string
		MALFORMED_FUNCTION_CALL   string
		IMAGE_SAFETY              string
		IMAGE_PROHIBITED_CONTENT  string
		IMAGE_RECITATION          string
		IMAGE_OTHER               string
		UNEXPECTED_TOOL_CALL      string
		TOO_MANY_TOOL_CALLS       string
		NO_IMAGE                  string
		MISSING_THOUGHT_SIGNATURE string
		MALFORMED_RESPONSE        string
		CONTINUATION              string
		ESCALATION                string
		PUP_LIMITED_DISABLED      string
		MODEL_ARMOR               string
	}{
		FINISH_REASON_UNSPECIFIED: "FINISH_REASON_UNSPECIFIED",
		STOP:                      "STOP",
		MAX_TOKENS:                "MAX_TOKENS",
		SAFETY:                    "SAFETY",
		RECITATION:                "RECITATION",
		LANGUAGE:                  "LANGUAGE",
		OTHER:                     "OTHER",
		BLOCKLIST:                 "BLOCKLIST",
		PROHIBITED_CONTENT:        "PROHIBITED_CONTENT",
		SPII:                      "SPII",
		MALFORMED_FUNCTION_CALL:   "MALFORMED_FUNCTION_CALL",
		IMAGE_SAFETY:              "IMAGE_SAFETY",
		IMAGE_PROHIBITED_CONTENT:  "IMAGE_PROHIBITED_CONTENT",
		IMAGE_RECITATION:          "IMAGE_RECITATION",
		IMAGE_OTHER:               "IMAGE_OTHER",
		UNEXPECTED_TOOL_CALL:      "UNEXPECTED_TOOL_CALL",
		TOO_MANY_TOOL_CALLS:       "TOO_MANY_TOOL_CALLS",
		NO_IMAGE:                  "NO_IMAGE",
		MISSING_THOUGHT_SIGNATURE: "MISSING_THOUGHT_SIGNATURE",
		MALFORMED_RESPONSE:        "MALFORMED_RESPONSE",
		CONTINUATION:              "CONTINUATION",
		ESCALATION:                "ESCALATION",
		PUP_LIMITED_DISABLED:      "PUP_LIMITED_DISABLED",
		MODEL_ARMOR:               "MODEL_ARMOR",
	}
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
		if v := jsconv.StringProp(o, "apiVersion", ""); v != "" {
			c.APIVersion = v
		}
		if ho := rt.GetProp(o, "httpOptions"); ho != nil && ho != rt.Undefined && ho != rt.Null {
			if u := jsconv.StringProp(ho, "baseUrl", ""); u != "" {
				c.BaseURL = strings.TrimRight(u, "/")
			}
			if v := jsconv.StringProp(ho, "apiVersion", ""); v != "" {
				c.APIVersion = v
			}
			for k, v := range llmsse.ExtractHeaders(rt.GetProp(ho, "headers")) {
				c.Headers[k] = v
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
			endpoint = fmt.Sprintf("%s/%s/%s:streamGenerateContent?alt=sse", m.client.BaseURL, m.client.APIVersion, modelPath)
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

		// Build REST GenerateContentRequest body from @google/genai GenerateContentParameters.
		body := map[string]any{}
		if contents := rt.GetProp(params, "contents"); contents != nil && contents != rt.Undefined && contents != rt.Null {
			body["contents"] = jsconv.FromRT(contents)
		}
		if cfgMap, ok := jsconv.FromRT(cfg).(map[string]any); ok {
			genCfg := map[string]any{}
			for k, v := range cfgMap {
				switch k {
				case "abortSignal", "httpOptions":
					continue
				case "systemInstruction":
					if s, ok := v.(string); ok {
						body["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": s}}}
					} else {
						body["systemInstruction"] = v
					}
				case "tools", "toolConfig", "safetySettings", "cachedContent", "labels":
					body[k] = v
				default:
					genCfg[k] = v
				}
			}
			if len(genCfg) > 0 {
				body["generationConfig"] = genCfg
			}
		}

		resp, err := llmsse.PostJSON(ctx, endpoint, hdrs, body, func(st int, h http.Header, raw []byte) rt.Value {
			return llmsse.NewAPIError(st, h, raw)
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
