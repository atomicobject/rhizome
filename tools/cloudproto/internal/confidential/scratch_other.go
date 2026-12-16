//go:build !linux

package confidential

func VerifyScratch(string) error {
	return ErrUnsupportedPlatform
}
