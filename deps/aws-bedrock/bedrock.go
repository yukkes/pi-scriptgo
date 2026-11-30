// Package awsbedrock binds `@aws-sdk/client-bedrock-runtime` using aws-sdk-go-v2
// SigV4 signing + aws/protocol/eventstream decoding over net/http.
package awsbedrock

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
	"pi-scriptgo/deps/jsconv"
	smithyhttp "pi-scriptgo/deps/smithy-http"
	"scriptgo/rt"
)

// Enum constants matching @aws-sdk/client-bedrock-runtime.
var (
	ConversationRole = struct {
		USER      string
		ASSISTANT string
	}{
		USER:      "user",
		ASSISTANT: "assistant",
	}
	CachePointType = struct {
		DEFAULT string
	}{
		DEFAULT: "default",
	}
	CacheTTL = struct {
		FIVE_MINUTES string
		ONE_HOUR     string
	}{
		FIVE_MINUTES: "5m",
		ONE_HOUR:     "1h",
	}
	ToolResultStatus = struct {
		SUCCESS string
		ERROR   string
	}{
		SUCCESS: "success",
		ERROR:   "error",
	}
	StopReason = struct {
		END_TURN                      string
		TOOL_USE                      string
		MAX_TOKENS                    string
		STOP_SEQUENCE                 string
		GUARDRAIL_INTERVENED          string
		CONTENT_FILTERED              string
		MODEL_CONTEXT_WINDOW_EXCEEDED string
	}{
		END_TURN:                      "end_turn",
		TOOL_USE:                      "tool_use",
		MAX_TOKENS:                    "max_tokens",
		STOP_SEQUENCE:                 "stop_sequence",
		GUARDRAIL_INTERVENED:          "guardrail_intervened",
		CONTENT_FILTERED:              "content_filtered",
		MODEL_CONTEXT_WINDOW_EXCEEDED: "model_context_window_exceeded",
	}
	ImageFormat = struct {
		PNG  string
		JPEG string
		GIF  string
		WEBP string
	}{
		PNG:  "png",
		JPEG: "jpeg",
		GIF:  "gif",
		WEBP: "webp",
	}
)

// BedrockRuntimeServiceException models AWS Bedrock runtime exceptions.
type BedrockRuntimeServiceException struct {
	*rt.Error
	Metadata *rt.Object
}

func NewBedrockRuntimeServiceException(name, message string, statusCode int, requestID string) *BedrockRuntimeServiceException {
	e := rt.NewError(message)
	if name != "" {
		e.Name = name
	}
	meta := rt.NewObject()
	if statusCode > 0 {
		meta.Put("httpStatusCode", float64(statusCode))
	}
	if requestID != "" {
		meta.Put("requestId", requestID)
	}
	return &BedrockRuntimeServiceException{Error: e, Metadata: meta}
}

func (e *BedrockRuntimeServiceException) GetField(name string) (rt.Value, bool) {
	if name == "$metadata" {
		return e.Metadata, true
	}
	return e.Error.GetField(name)
}

// ConverseStreamCommand wraps the command input for Bedrock ConverseStream.
type ConverseStreamCommand struct {
	Input rt.Value
}

func NewConverseStreamCommand(input rt.Value) *ConverseStreamCommand {
	return &ConverseStreamCommand{Input: input}
}

// MiddlewareStack implements the subset of Smithy's client.middlewareStack used by Pi.
type MiddlewareStack struct {
	client *BedrockRuntimeClient
}

func (m *MiddlewareStack) Add(fn rt.Value, _ ...rt.Value)           {}
func (m *MiddlewareStack) AddRelativeTo(fn rt.Value, _ ...rt.Value) {}

func (m *MiddlewareStack) GetField(name string) (rt.Value, bool) {
	switch name {
	case "add":
		return func(args ...rt.Value) rt.Value { return rt.Undefined }, true
	case "addRelativeTo":
		return func(args ...rt.Value) rt.Value { return rt.Undefined }, true
	}
	return nil, false
}
func (m *MiddlewareStack) SetField(string, rt.Value) bool { return false }
func (m *MiddlewareStack) HasMethod(name string) bool {
	return name == "add" || name == "addRelativeTo"
}
func (m *MiddlewareStack) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "add" || name == "addRelativeTo" {
		return rt.Undefined, true
	}
	return nil, false
}

// BedrockRuntimeClient sends signed ConverseStream requests and decodes AWS eventstream frames.
type BedrockRuntimeClient struct {
	Region          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	BearerToken     string
	ProxyURL        string
	CustomHeaders   map[string]string
	MiddlewareStack *MiddlewareStack
}

// NewBedrockRuntimeClient implements `new BedrockRuntimeClient(config)`.
func NewBedrockRuntimeClient(config ...rt.Value) *BedrockRuntimeClient {
	c := &BedrockRuntimeClient{
		Region:        os.Getenv("AWS_REGION"),
		CustomHeaders: map[string]string{},
	}
	c.MiddlewareStack = &MiddlewareStack{client: c}
	if len(config) > 0 && config[0] != nil && config[0] != rt.Undefined && config[0] != rt.Null {
		cfg := config[0]
		if r := jsconv.StringProp(cfg, "region", ""); r != "" {
			c.Region = r
		}
		if ep := jsconv.StringProp(cfg, "endpoint", ""); ep != "" {
			c.Endpoint = strings.TrimRight(ep, "/")
		}
		if creds := rt.GetProp(cfg, "credentials"); creds != nil && creds != rt.Undefined && creds != rt.Null {
			c.AccessKeyID = jsconv.StringProp(creds, "accessKeyId", "")
			c.SecretAccessKey = jsconv.StringProp(creds, "secretAccessKey", "")
			c.SessionToken = jsconv.StringProp(creds, "sessionToken", "")
		}
		if tok := rt.GetProp(cfg, "token"); tok != nil && tok != rt.Undefined && tok != rt.Null {
			c.BearerToken = jsconv.StringProp(tok, "token", "")
		}
		if rh := rt.GetProp(cfg, "requestHandler"); rh != nil && rh != rt.Undefined {
			if nh, ok := rh.(*smithyhttp.NodeHttpHandler); ok && nh != nil {
				if nh.HTTPSProxy != "" {
					c.ProxyURL = nh.HTTPSProxy
				} else if nh.HTTPProxy != "" {
					c.ProxyURL = nh.HTTPProxy
				}
			}
		}
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.AccessKeyID == "" {
		c.AccessKeyID = os.Getenv("AWS_ACCESS_KEY_ID")
		c.SecretAccessKey = os.Getenv("AWS_SECRET_ACCESS_KEY")
		c.SessionToken = os.Getenv("AWS_SESSION_TOKEN")
	}
	return c
}

func (c *BedrockRuntimeClient) GetField(name string) (rt.Value, bool) {
	switch name {
	case "middlewareStack":
		return c.MiddlewareStack, true
	case "send":
		return func(args ...rt.Value) rt.Value {
			var cmd rt.Value
			if len(args) > 0 {
				cmd = args[0]
			}
			return c.Send(cmd, args[1:]...)
		}, true
	}
	return nil, false
}
func (c *BedrockRuntimeClient) SetField(string, rt.Value) bool { return false }
func (c *BedrockRuntimeClient) HasMethod(name string) bool     { return name == "send" }
func (c *BedrockRuntimeClient) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "send" {
		var cmd rt.Value
		if len(args) > 0 {
			cmd = args[0]
		}
		return c.Send(cmd, args[1:]...), true
	}
	return nil, false
}

// Send executes a ConverseStreamCommand over HTTP and returns `{ $metadata, stream }`.
func (c *BedrockRuntimeClient) Send(command rt.Value, opts ...rt.Value) *rt.Promise[*rt.Object] {
	return rt.Async(func() (*rt.Object, error) {
		cmd, ok := command.(*ConverseStreamCommand)
		if !ok || cmd == nil {
			return nil, fmt.Errorf("unsupported Bedrock command")
		}
		ctx := context.Background()
		if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
			if sig := rt.GetProp(opts[0], "abortSignal"); sig != nil && sig != rt.Undefined && sig != rt.Null {
				if as, ok := sig.(*rt.AbortSignal); ok && as != nil {
					ctx = as.Context()
				}
			}
		}

		inputMap, _ := jsconv.FromRT(cmd.Input).(map[string]any)
		modelID, _ := inputMap["modelId"].(string)
		bodyMap := make(map[string]any, len(inputMap))
		for k, v := range inputMap {
			if k == "modelId" {
				continue
			}
			bodyMap[k] = v
		}
		bodyBytes, err := json.Marshal(bodyMap)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal Bedrock ConverseStream input: %w", err)
		}

		base := c.Endpoint
		if base == "" {
			base = fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", c.Region)
		}
		reqURL := fmt.Sprintf("%s/model/%s/converse-stream", base, url.PathEscape(modelID))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/vnd.amazon.eventstream")
		for k, v := range c.CustomHeaders {
			req.Header.Set(k, v)
		}

		if c.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.BearerToken)
		} else {
			sum := sha256.Sum256(bodyBytes)
			payloadHash := hex.EncodeToString(sum[:])
			signer := v4.NewSigner()
			creds := aws.Credentials{
				AccessKeyID:     c.AccessKeyID,
				SecretAccessKey: c.SecretAccessKey,
				SessionToken:    c.SessionToken,
			}
			if err := signer.SignHTTP(ctx, creds, req, payloadHash, "bedrock", c.Region, time.Now().UTC()); err != nil {
				return nil, fmt.Errorf("SigV4 sign failed: %w", err)
			}
		}

		httpClient := &http.Client{}
		if c.ProxyURL != "" {
			if pu, err := url.Parse(c.ProxyURL); err == nil {
				httpClient.Transport = &http.Transport{Proxy: http.ProxyURL(pu)}
			}
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		reqID := resp.Header.Get("x-amzn-requestid")
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			rawErr, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			errType := resp.Header.Get("x-amzn-errortype")
			if idx := strings.IndexByte(errType, ':'); idx >= 0 {
				errType = errType[:idx]
			}
			if errType == "" {
				errType = "BedrockRuntimeServiceException"
			}
			msg := strings.TrimSpace(string(rawErr))
			var parsed struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(rawErr, &parsed) == nil && parsed.Message != "" {
				msg = parsed.Message
			}
			return nil, &rt.Thrown{Value: NewBedrockRuntimeServiceException(errType, msg, resp.StatusCode, reqID)}
		}

		// Decode AWS eventstream frames into a scriptgo AsyncGenerator.
		streamGen := rt.NewAsyncGenerator(func(yield func(rt.Value)) {
			defer resp.Body.Close()
			dec := eventstream.NewDecoder()
			buf := make([]byte, 0, 16*1024)
			for {
				msg, err := dec.Decode(resp.Body, buf)
				if err == io.EOF {
					return
				}
				if err != nil {
					rt.Throw(rt.NewError("eventstream decode error: " + err.Error()))
				}
				msgType := headerStr(msg.Headers, ":message-type")
				if msgType == "exception" {
					exType := headerStr(msg.Headers, ":exception-type")
					var payload map[string]any
					_ = json.Unmarshal(msg.Payload, &payload)
					m, _ := payload["message"].(string)
					if m == "" {
						m = string(msg.Payload)
					}
					ex := NewBedrockRuntimeServiceException(exType, m, resp.StatusCode, reqID)
					ev := rt.NewObject()
					key := lowerFirst(exType)
					if key == "" {
						key = "internalServerException"
					}
					ev.Put(key, ex)
					yield(ev)
					return
				}
				evType := headerStr(msg.Headers, ":event-type")
				var payload any
				if len(msg.Payload) > 0 {
					_ = json.Unmarshal(msg.Payload, &payload)
				}
				ev := rt.NewObject()
				if evType != "" {
					ev.Put(evType, jsconv.ToRT(payload))
				}
				yield(ev)
			}
		})

		meta := rt.NewObject()
		meta.Put("httpStatusCode", float64(resp.StatusCode))
		if reqID != "" {
			meta.Put("requestId", reqID)
		}
		out := rt.NewObject()
		out.Put("$metadata", meta)
		out.Put("stream", streamGen)
		return out, nil
	})
}

func headerStr(hs eventstream.Headers, name string) string {
	v := hs.Get(name)
	if v == nil {
		return ""
	}
	return v.String()
}

func lowerFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s[:1]) + s[1:]
}
