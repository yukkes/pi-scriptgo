// Package httpsproxyagent binds `https-proxy-agent` to a lightweight proxy config wrapper.
package httpsproxyagent

import "scriptgo/rt"

// HttpsProxyAgent carries a configured HTTPS proxy URL for net/http transport setup.
type HttpsProxyAgent struct {
	ProxyURL string
}

// NewHttpsProxyAgent implements `new HttpsProxyAgent(proxy, opts?)`.
func NewHttpsProxyAgent(proxy rt.Value, _ ...rt.Value) *HttpsProxyAgent {
	return &HttpsProxyAgent{ProxyURL: rt.ToString(proxy)}
}
