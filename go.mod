module pi-scriptgo

go 1.27.0

require (
	github.com/alecthomas/chroma/v2 v2.27.0
	github.com/aws/aws-sdk-go-v2 v1.41.5
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.7.8
	github.com/aws/aws-sdk-go-v2/credentials v1.19.14
	github.com/dlclark/regexp2 v1.12.0
	github.com/dop251/goja v0.0.0-20250630131328-58d95d85e994
	github.com/gofrs/flock v0.13.0
	github.com/tetratelabs/wazero v1.11.0
	golang.org/x/image v0.39.0
	golang.org/x/net v0.63.0
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.44.0
	scriptgo v0.0.0
)

require (
	github.com/aws/smithy-go v1.24.3 // indirect
	github.com/dlclark/regexp2/v2 v2.2.1 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	golang.org/x/term v0.48.0 // indirect
)

replace scriptgo => ../scriptgo
