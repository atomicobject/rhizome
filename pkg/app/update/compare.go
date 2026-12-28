package update

import "github.com/atomicobject/rhizome/pkg/vault/version"

// CompareVersions orders release versions. The bool is false for unparsable
// versions; the integer is negative, zero, or positive when a is before, equal
// to, or after b. A leading v is optional for app bundle short versions.
func CompareVersions(a, b string) (int, bool) {
	return version.CompareSemver(a, b)
}
