package managed

import _ "embed"

//go:embed stack.yaml
var embeddedStackTemplate string

//go:embed Dockerfile.reader
var embeddedReaderDockerfile []byte

//go:embed Dockerfile.pause
var embeddedPauseDockerfile []byte

//go:embed Dockerfile.genpolicy
var embeddedGenpolicyDockerfile []byte

//go:embed pause.go
var embeddedPauseSource []byte

//go:embed nitro-sandboxes-runtime-v1.pub
var embeddedGenpolicyPubKey []byte

func StackTemplate() string {
	return embeddedStackTemplate
}

func ReaderDockerfile() []byte {
	return append([]byte(nil), embeddedReaderDockerfile...)
}

func PauseDockerfile() []byte {
	return append([]byte(nil), embeddedPauseDockerfile...)
}

func GenpolicyDockerfile() []byte {
	return append([]byte(nil), embeddedGenpolicyDockerfile...)
}

func PauseSource() []byte {
	return append([]byte(nil), embeddedPauseSource...)
}

func GenpolicyPubKey() []byte {
	return append([]byte(nil), embeddedGenpolicyPubKey...)
}
