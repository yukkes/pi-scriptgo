// Package awscred binds `@aws-sdk/credential-provider-node` using aws-sdk-go-v2/credentials.
package awscred

import (
	"context"
	"os"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"scriptgo/rt"
)

// DefaultProvider implements `defaultProvider(init?)` returning an async credential resolver.
func DefaultProvider(_ ...rt.Value) func(rt.Value) *rt.Promise[rt.Value] {
	return func(_ rt.Value) *rt.Promise[rt.Value] {
		return rt.Async(func() (rt.Value, error) {
			ak := os.Getenv("AWS_ACCESS_KEY_ID")
			sk := os.Getenv("AWS_SECRET_ACCESS_KEY")
			st := os.Getenv("AWS_SESSION_TOKEN")
			prov := credentials.NewStaticCredentialsProvider(ak, sk, st)
			c, err := prov.Retrieve(context.Background())
			if err != nil {
				return nil, err
			}
			obj := rt.NewObject()
			obj.Put("accessKeyId", c.AccessKeyID)
			obj.Put("secretAccessKey", c.SecretAccessKey)
			if c.SessionToken != "" {
				obj.Put("sessionToken", c.SessionToken)
			}
			return obj, nil
		})
	}
}
