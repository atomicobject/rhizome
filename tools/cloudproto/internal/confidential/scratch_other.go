//go:build !linux

package confidential

func VerifyScratch(string) error {
	return ErrUnsupportedPlatform
}

func peakRSSKiB() int64 { return 0 }
