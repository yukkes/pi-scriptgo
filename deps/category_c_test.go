package deps_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pi-scriptgo/deps/anthropic"
	googlegenai "pi-scriptgo/deps/google-genai"
	"pi-scriptgo/deps/llmsse"
	"pi-scriptgo/deps/openai"
	"scriptgo/rt"
)

func TestCategoryCMockSSEAdapters(t *testing.T) {
	t.Run("openai_chat_completions_sse", func(t *testing.T) {
		var gotAuth, gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("x-request-id", "oai-req-1")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hello \"}}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OpenAI\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer srv.Close()

		var chunks []string
		var reqID string
		rt.RunAsyncVoid(func() {
			client := openai.NewDefault(rt.NewObject("apiKey", "sk-test", "baseURL", srv.URL+"/v1"))
			wr := rt.Await(client.Chat.Completions.Create(rt.NewObject("model", "gpt-4o", "stream", true)).WithResponse())
			resp := rt.GetProp(wr, "response")
			hdrs := rt.GetProp(resp, "headers")
			reqID = rt.ToString(rt.CallMethod(hdrs, "get", "x-request-id"))
			gen := rt.GetProp(wr, "data").(*rt.AsyncGenerator[rt.Value])
			for {
				item := rt.Await(gen.Next())
				if item.Done {
					break
				}
				chunks = append(chunks, rt.ToString(rt.JSONStringify(item.Value)))
			}
		})
		rt.Drain()

		if gotAuth != "Bearer sk-test" || gotPath != "/v1/chat/completions" {
			t.Fatalf("unexpected request: auth=%q path=%q", gotAuth, gotPath)
		}
		if reqID != "oai-req-1" {
			t.Fatalf("unexpected x-request-id: %q", reqID)
		}
		if len(chunks) != 3 || !strings.Contains(chunks[0], "Hello ") || !strings.Contains(chunks[1], "OpenAI") {
			t.Fatalf("unexpected openai chunks: %v", chunks)
		}
	})

	t.Run("anthropic_messages_sse_and_api_error", func(t *testing.T) {
		var gotKey, gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-api-key")
			gotPath = r.URL.Path
			if r.Header.Get("x-fail") == "1" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"bad tool"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi Claude\"}}\n\n")
			fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		defer srv.Close()

		var bodyText string
		var gotErr *llmsse.APIError
		rt.RunAsyncVoid(func() {
			client := anthropic.NewDefault(rt.NewObject("apiKey", "ant-key", "baseURL", srv.URL))
			resp := rt.Await(client.Beta.Messages.Create(rt.NewObject("model", "claude-sonnet-4-5", "stream", true)).AsResponse())
			bodyText = rt.Await(resp.Text())

			// Also test APIError rejection shape.
			func() {
				defer func() {
					if r := recover(); r != nil {
						if th, ok := r.(*rt.Thrown); ok {
							gotErr, _ = th.Value.(*llmsse.APIError)
						}
					}
				}()
				_ = rt.Await(client.Beta.Messages.Create(
					rt.NewObject("model", "claude-sonnet-4-5", "stream", true),
					rt.NewObject("headers", rt.NewObject("x-fail", "1")),
				).AsResponse())
			}()
		})
		rt.Drain()

		if gotKey != "ant-key" || gotPath != "/v1/messages" {
			t.Fatalf("unexpected anthropic request: key=%q path=%q", gotKey, gotPath)
		}
		if !strings.Contains(bodyText, "Hi Claude") || !strings.Contains(bodyText, "message_stop") {
			t.Fatalf("unexpected anthropic response text: %q", bodyText)
		}
		if gotErr == nil || gotErr.Status != 400 || rt.GetProp(gotErr, "type") != "invalid_request_error" {
			t.Fatalf("unexpected anthropic APIError: %+v", gotErr)
		}
	})

	t.Run("google_genai_sse", func(t *testing.T) {
		var gotKey, gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-goog-api-key")
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Hello Gemini\"}]}}]}\n\n")
			fmt.Fprint(w, "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n")
		}))
		defer srv.Close()

		var chunks []string
		rt.RunAsyncVoid(func() {
			client := googlegenai.NewGoogleGenAI(rt.NewObject(
				"apiKey", "gem-key",
				"httpOptions", rt.NewObject("baseUrl", srv.URL),
			))
			gen := rt.Await(client.Models.GenerateContentStream(rt.NewObject(
				"model", "gemini-2.5-pro",
				"contents", rt.FromSlice([]rt.Value{}),
			)))
			for {
				item := rt.Await(gen.Next())
				if item.Done {
					break
				}
				chunks = append(chunks, rt.ToString(rt.JSONStringify(item.Value)))
			}
		})
		rt.Drain()

		if gotKey != "gem-key" || gotPath != "/v1beta/models/gemini-2.5-pro:streamGenerateContent" {
			t.Fatalf("unexpected gemini request: key=%q path=%q", gotKey, gotPath)
		}
		if len(chunks) != 2 || !strings.Contains(chunks[0], "Hello Gemini") || !strings.Contains(chunks[1], "STOP") {
			t.Fatalf("unexpected gemini chunks: %v", chunks)
		}
	})
}
