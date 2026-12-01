package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"pi-scriptgo/deps/llmsse"

	"scriptgo/rt"
)

// Workload identity federation (the SDK's `config` option with an
// oidc_federation authentication): the client exchanges an external OIDC
// identity token for a short-lived Anthropic access token, caches it, and
// sends it as a Bearer token. Clones made with withOptions share the cache.

const (
	oauthAPIBeta   = "oauth-2025-04-20"
	federationBeta = "oidc-federation-2026-04-01"
	sdkVersion     = "0.129.0"
)

type federation struct {
	organizationID   string
	workspaceID      string
	ruleID           string
	serviceAccountID string
	tokenFile        string

	token     string
	expiresAt time.Time
}

// parseFederation reads the SDK `config` option.
func parseFederation(cfg rt.Value) *federation {
	if rt.IsNullish(cfg) {
		return nil
	}
	auth := rt.GetProp(cfg, "authentication")
	if rt.IsNullish(auth) || rt.ToString(rt.GetProp(auth, "type")) != "oidc_federation" {
		return nil
	}
	str := func(v rt.Value) string {
		if rt.IsNullish(v) {
			return ""
		}
		return rt.ToString(v)
	}
	f := &federation{
		organizationID:   str(rt.GetProp(cfg, "organization_id")),
		workspaceID:      str(rt.GetProp(cfg, "workspace_id")),
		ruleID:           str(rt.GetProp(auth, "federation_rule_id")),
		serviceAccountID: str(rt.GetProp(auth, "service_account_id")),
	}
	if it := rt.GetProp(auth, "identity_token"); !rt.IsNullish(it) {
		f.tokenFile = str(rt.GetProp(it, "path"))
	}
	return f
}

// accessToken returns the cached token, exchanging the identity token when
// none is cached or it expires within 120 seconds.
func (f *federation) accessToken(ctx context.Context, fetch rt.Value, baseURL string) (string, error) {
	if f.token != "" && time.Until(f.expiresAt) > 120*time.Second {
		return f.token, nil
	}
	if err := requireSecureTokenEndpoint(baseURL); err != nil {
		return "", err
	}
	if f.tokenFile == "" {
		return "", wiError("Identity token file path is empty")
	}
	raw, err := os.ReadFile(f.tokenFile)
	if err != nil {
		return "", wiError("Failed to read identity token file at " + f.tokenFile + ": " + rt.ErrorFromGo(err).Message)
	}
	jwt := strings.TrimSpace(string(raw))
	if jwt == "" {
		return "", wiError("Identity token file at " + f.tokenFile + " is empty")
	}
	body := map[string]any{
		"grant_type":         "urn:ietf:params:oauth:grant-type:jwt-bearer",
		"assertion":          jwt,
		"federation_rule_id": f.ruleID,
		"organization_id":    f.organizationID,
	}
	if f.serviceAccountID != "" {
		body["service_account_id"] = f.serviceAccountID
	}
	if f.workspaceID != "" {
		body["workspace_id"] = f.workspaceID
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/oauth/token"
	hdrs := map[string]string{
		"Content-Type":   "application/json",
		"anthropic-beta": oauthAPIBeta + "," + federationBeta,
		"User-Agent":     "anthropic-sdk-typescript/" + sdkVersion + " oidcFederationProvider",
	}
	resp, err := llmsse.PostJSONVia(ctx, fetch, endpoint, hdrs, body, func(st int, h http.Header, b []byte) rt.Value {
		msg := "Token exchange failed with status " + rt.NumberToString(float64(st))
		if id := h.Get("Request-Id"); id != "" {
			msg += " (request-id " + id + ")"
		}
		return wiErrorValue(msg + ": " + string(b))
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var data struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   any    `json:"expires_in"`
	}
	if json.Unmarshal(text, &data) != nil {
		return "", wiError("Token endpoint returned invalid JSON")
	}
	if data.AccessToken == "" {
		return "", wiError("Token endpoint response missing access_token")
	}
	expiresIn := rt.ToNumber(data.ExpiresIn)
	if data.ExpiresIn == nil || expiresIn != expiresIn {
		return "", wiError("Token endpoint response missing required fields")
	}
	f.token = data.AccessToken
	f.expiresAt = time.Now().Add(time.Duration(expiresIn * float64(time.Second)))
	return f.token, nil
}

func requireSecureTokenEndpoint(baseURL string) error {
	if baseURL == "" {
		return nil
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return wiError(`Invalid token endpoint base URL "` + baseURL + `": ` + err.Error())
	}
	if u.Scheme == "https" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return nil
	}
	return wiError(`Refusing to send credential over non-https token endpoint "` + baseURL + `"`)
}

func wiErrorValue(msg string) rt.Value {
	e := rt.NewError(msg)
	e.Name = "WorkloadIdentityError"
	return e
}

func wiError(msg string) error { return &rt.Thrown{Value: wiErrorValue(msg)} }

// addOAuthBeta appends the beta token auth requires to anthropic-beta.
func addOAuthBeta(hdrs map[string]string) {
	existing := hdrs["anthropic-beta"]
	for _, p := range strings.Split(existing, ",") {
		if strings.TrimSpace(p) == oauthAPIBeta {
			return
		}
	}
	if existing == "" {
		hdrs["anthropic-beta"] = oauthAPIBeta
	} else {
		hdrs["anthropic-beta"] = existing + "," + oauthAPIBeta
	}
}

// withOptions is client.withOptions(options): a client with the options
// overridden, sharing this one's auth state.
func (c *Default) withOptions(o rt.Value) *Default {
	n := *c
	if !rt.IsNullish(o) {
		if u := rt.GetProp(o, "baseURL"); !rt.IsNullish(u) {
			n.BaseURL = strings.TrimRight(rt.ToString(u), "/")
		}
		if f := rt.GetProp(o, "fetch"); rt.TypeOf(f) == "function" {
			n.Fetch = f
		}
		if rt.HasProp(o, "defaultHeaders") {
			n.defaultHeadersRaw = rt.GetProp(o, "defaultHeaders")
		}
	}
	n.Messages = &MessagesAPI{client: &n, isBeta: false}
	n.Beta = &BetaAPI{Messages: &MessagesAPI{client: &n, isBeta: true}}
	return &n
}

func (c *Default) HasMethod(name string) bool { return name == "withOptions" }
func (c *Default) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if name == "withOptions" {
		var o rt.Value
		if len(args) > 0 {
			o = args[0]
		}
		return c.withOptions(o), true
	}
	return nil, false
}
