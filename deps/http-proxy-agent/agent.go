// Package httpproxyagent binds `http-proxy-agent` to a lightweight proxy config wrapper.
package httpproxyagent

import "scriptgo/rt"

// HttpProxyAgent carries a configured HTTP proxy URL for net/http transport setup.
type HttpProxyAgent struct {
	ProxyURL string
}

// NewHttpProxyAgent implements `new HttpProxyAgent(proxy, opts?)`.
func NewHttpProxyAgent(proxy rt.Value, _ ...rt.Value) *HttpProxyAgent {
	return &HttpProxyAgent{ProxyURL: rt.ToString(proxy)}
}
