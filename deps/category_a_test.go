package deps_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
	awsbedrock "pi-scriptgo/deps/aws-bedrock"
	awscred "pi-scriptgo/deps/aws-cred"
	httpproxyagent "pi-scriptgo/deps/http-proxy-agent"
	httpsproxyagent "pi-scriptgo/deps/https-proxy-agent"
	"pi-scriptgo/deps/photon"
	properlockfile "pi-scriptgo/deps/proper-lockfile"
	quickjswasi "pi-scriptgo/deps/quickjs-wasi"
	smithyhttp "pi-scriptgo/deps/smithy-http"
	"pi-scriptgo/deps/undici"
	"scriptgo/rt"
)

func TestCategoryAAdapters(t *testing.T) {
	t.Run("proper-lockfile", func(t *testing.T) {
		tmp := filepath.Join(t.TempDir(), "auth.json")
		if err := os.WriteFile(tmp, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		release := properlockfile.LockSync(tmp)
		if !properlockfile.CheckSync(tmp) {
			t.Fatal("expected file to be locked")
		}
		// Second lock attempt must throw ELOCKED.
		var caughtCode string
		func() {
			defer func() {
				if r := recover(); r != nil {
					if th, ok := r.(*rt.Thrown); ok {
						if errObj, ok := th.Value.(*rt.Error); ok {
							caughtCode = rt.ToString(errObj.Code)
						}
					}
				}
			}()
			properlockfile.LockSync(tmp)
		}()
		if caughtCode != "ELOCKED" {
			t.Fatalf("expected ELOCKED on contested lock, got %q", caughtCode)
		}
		release()
		if properlockfile.CheckSync(tmp) {
			t.Fatal("expected file to be unlocked after release")
		}
	})

	t.Run("photon", func(t *testing.T) {
		src := image.NewNRGBA(image.Rect(0, 0, 16, 8))
		for y := 0; y < 8; y++ {
			for x := 0; x < 16; x++ {
				src.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 32), B: 128, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			t.Fatal(err)
		}
		img := photon.NewFromByteslice(rt.BytesFromSlice(buf.Bytes(), false))
		defer img.Free()
		if img.Get_width() != 16 || img.Get_height() != 8 {
			t.Fatalf("unexpected decoded dimensions %vx%v", img.Get_width(), img.Get_height())
		}
		resized := photon.Resize(img, 8, 4, rt.GetProp(photon.SamplingFilter, "Lanczos3"))
		defer resized.Free()
		if resized.Get_width() != 8 || resized.Get_height() != 4 {
			t.Fatalf("unexpected resized dimensions %vx%v", resized.Get_width(), resized.Get_height())
		}
		photon.Fliph(resized)
		photon.Flipv(resized)
		pngBytes := resized.Get_bytes()
		if len(pngBytes.Data) == 0 {
			t.Fatal("empty PNG output")
		}
		jpgBytes := resized.Get_bytes_jpeg(80)
		if len(jpgBytes.Data) < 2 || jpgBytes.Data[0] != 0xff || jpgBytes.Data[1] != 0xd8 {
			t.Fatal("invalid JPEG output header")
		}
	})

	t.Run("http_proxy_and_undici", func(t *testing.T) {
		ha := httpproxyagent.NewHttpProxyAgent("http://127.0.0.1:8080")
		hsa := httpsproxyagent.NewHttpsProxyAgent("http://127.0.0.1:8080")
		nh := smithyhttp.NewNodeHttpHandler(rt.NewObject("httpAgent", ha, "httpsAgent", hsa))
		if nh.HTTPProxy != "http://127.0.0.1:8080" || nh.HTTPSProxy != "http://127.0.0.1:8080" {
			t.Fatalf("unexpected proxy handler: %+v", nh)
		}
		agent := undici.NewEnvHttpProxyAgent(rt.NewObject("headersTimeout", float64(5000)))
		undici.SetGlobalDispatcher(agent)
		undici.Install()
	})

	t.Run("quickjs-wasi_wazero", func(t *testing.T) {
		// Minimal valid WebAssembly module (magic + version 1) instantiated through wazero.
		minWasm := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
		var vm *quickjswasi.VM
		rt.RunAsyncVoid(func() {
			p := quickjswasi.QuickJS.Create(rt.NewObject("wasm", rt.BytesFromSlice(minWasm, false)))
			vm = rt.Await(p)
		})
		rt.Drain()
		if vm == nil {
			t.Fatal("expected QuickJS VM instance")
		}
		defer vm.Dispose()
		if quickjswasi.MAX_STACK_SIZE <= 0 {
			t.Fatal("expected positive MAX_STACK_SIZE")
		}
	})

	t.Run("aws_bedrock_converse_stream", func(t *testing.T) {
		var gotAuth string
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			w.Header().Set("x-amzn-requestid", "req-test-123")
			w.WriteHeader(http.StatusOK)

			enc := eventstream.NewEncoder()
			writeEv := func(evType, payloadJSON string) {
				msg := eventstream.Message{
					Headers: eventstream.Headers{
						{Name: ":message-type", Value: eventstream.StringValue("event")},
						{Name: ":event-type", Value: eventstream.StringValue(evType)},
						{Name: ":content-type", Value: eventstream.StringValue("application/json")},
					},
					Payload: []byte(payloadJSON),
				}
				_ = enc.Encode(w, msg)
			}
			writeEv("messageStart", `{"role":"assistant"}`)
			writeEv("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Hello Bedrock"}}`)
			writeEv("messageStop", `{"stopReason":"end_turn"}`)
		}))
		defer srv.Close()

		t.Setenv("AWS_ACCESS_KEY_ID", "AKIAIOSFODNN7EXAMPLE")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")

		var events []string
		var reqID string
		rt.RunAsyncVoid(func() {
			credFn := awscred.DefaultProvider()
			creds := rt.Await(credFn(rt.Undefined))
			client := awsbedrock.NewBedrockRuntimeClient(rt.NewObject(
				"region", "us-east-1",
				"endpoint", srv.URL,
				"credentials", creds,
			))
			cmd := awsbedrock.NewConverseStreamCommand(rt.NewObject(
				"modelId", "anthropic.claude-3-5-sonnet",
				"messages", rt.FromSlice([]rt.Value{}),
			))
			resp := rt.Await(client.Send(cmd))
			meta := rt.GetProp(resp, "$metadata")
			reqID = rt.ToString(rt.GetProp(meta, "requestId"))
			stream := rt.GetProp(resp, "stream").(*rt.AsyncGenerator[rt.Value])
			for {
				res := rt.Await(stream.Next())
				if res.Done {
					break
				}
				events = append(events, rt.ToString(rt.JSONStringify(res.Value)))
			}
		})
		rt.Drain()

		if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 ") {
			t.Fatalf("expected SigV4 Authorization header, got %q", gotAuth)
		}
		if gotPath != "/model/anthropic.claude-3-5-sonnet/converse-stream" {
			t.Fatalf("unexpected request path: %q", gotPath)
		}
		if reqID != "req-test-123" {
			t.Fatalf("unexpected requestId: %q", reqID)
		}
		if len(events) != 3 || !strings.Contains(events[1], "Hello Bedrock") || !strings.Contains(events[2], "end_turn") {
			t.Fatalf("unexpected bedrock stream events: %v", events)
		}
	})
}
