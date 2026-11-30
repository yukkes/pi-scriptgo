// Package smithyhttp binds `@smithy/node-http-handler` to a net/http transport config wrapper.
package smithyhttp

import (
	httpproxyagent "pi-scriptgo/deps/http-proxy-agent"
	httpsproxyagent "pi-scriptgo/deps/https-proxy-agent"
	"scriptgo/rt"
)

// NodeHttpHandler stores proxy settings configured by BedrockRuntimeClient callers.
type NodeHttpHandler struct {
	HTTPProxy  string
	HTTPSProxy string
}

// NewNodeHttpHandler implements `new NodeHttpHandler(options?)`.
func NewNodeHttpHandler(opts ...rt.Value) *NodeHttpHandler {
	h := &NodeHttpHandler{}
	if len(opts) > 0 && opts[0] != nil && opts[0] != rt.Undefined && opts[0] != rt.Null {
		if a := rt.GetProp(opts[0], "httpAgent"); a != nil && a != rt.Undefined {
			if pa, ok := a.(*httpproxyagent.HttpProxyAgent); ok && pa != nil {
				h.HTTPProxy = pa.ProxyURL
			}
		}
		if a := rt.GetProp(opts[0], "httpsAgent"); a != nil && a != rt.Undefined {
			if pa, ok := a.(*httpsproxyagent.HttpsProxyAgent); ok && pa != nil {
				h.HTTPSProxy = pa.ProxyURL
			}
		}
	}
	return h
}
