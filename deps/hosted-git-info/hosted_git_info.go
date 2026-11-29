// Package hostedgitinfo binds the npm `hosted-git-info` package to PiG's pure-Go hostedGitFromURL.
package hostedgitinfo

import "scriptgo/rt"

// FromUrl implements `hostedGitInfo.fromUrl(giturl, opts?)`.
func FromUrl(giturl string, _ ...rt.Value) rt.Value {
	info := hostedGitFromURL(giturl)
	if info == nil {
		return rt.Undefined
	}
	obj := rt.NewObject()
	obj.Put("domain", info.domain)
	if info.user != nil {
		obj.Put("user", *info.user)
	} else {
		obj.Put("user", rt.Null)
	}
	obj.Put("project", info.project)
	if info.committish != "" {
		obj.Put("committish", info.committish)
	} else {
		obj.Put("committish", rt.Undefined)
	}
	return obj
}
