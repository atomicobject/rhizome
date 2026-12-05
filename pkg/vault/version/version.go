package version

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"
)

// Version is the current rhizome version. Goreleaser overrides it at build
// time via -X so tagged releases reflect the cut version.
var Version = "v0.56.0"

// Channel is "release" in builds made by the release tooling (Goreleaser and
// make build-release set it with -X) and "dev" in every other build, such as
// make build. Development builds use the local team API gateway.
var Channel = "dev"

// Commit, Dirty, and Branch carry VCS metadata for development builds. They
// may be set via -X ldflags (for example by build-rzm.mjs) and otherwise fall
// back to Go's embedded VCS build info when Channel != "release". Release
// builds leave Branch empty and build with -buildvcs=false for reproducibility.
var (
	Commit = ""
	Dirty  = ""
	Branch = ""
)

func init() {
	if !Development() {
		return
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if Commit == "" {
				Commit = shortCommit(setting.Value)
			}
		case "vcs.modified":
			if Dirty == "" {
				Dirty = setting.Value
			}
		}
	}
}

func shortCommit(rev string) string {
	rev = strings.TrimSpace(rev)
	if len(rev) > 9 {
		return rev[:9]
	}
	return rev
}

// Development reports whether this binary is a development build.
func Development() bool { return Channel != "release" }

// NormalizedChannel returns "release" or "dev".
func NormalizedChannel(channel string) string {
	if strings.TrimSpace(channel) == "release" {
		return "release"
	}
	return "dev"
}

// BuildIdentity describes a concrete Rhizome build, distinguishing dev builds
// from release builds that share a base semver version string.
type BuildIdentity struct {
	Version string `json:"version"`
	Channel string `json:"channel"`
	Commit  string `json:"commit,omitempty"`
	Dirty   bool   `json:"dirty,omitempty"`
	Branch  string `json:"branch,omitempty"`
	BuildID string `json:"buildId,omitempty"`
}

// Current returns this binary's build identity (without BuildID, which callers
// populate from the executable file when needed).
func Current() BuildIdentity {
	id := BuildIdentity{
		Version: strings.TrimSpace(Version),
		Channel: NormalizedChannel(Channel),
	}
	if id.Channel != "release" {
		id.Commit = shortCommit(Commit)
		id.Dirty = strings.EqualFold(strings.TrimSpace(Dirty), "true")
		id.Branch = strings.TrimSpace(Branch)
	}
	return id
}

// IsDev reports whether this identity represents a development build.
func (b BuildIdentity) IsDev() bool {
	return NormalizedChannel(b.Channel) != "release"
}

// Display returns a concise human-readable label for this build.
func (b BuildIdentity) Display() string {
	v := strings.TrimSpace(b.Version)
	if v == "" {
		v = "unknown"
	}
	if !b.IsDev() {
		return v
	}
	parts := []string{"dev"}
	if b.Commit != "" {
		c := b.Commit
		if b.Dirty {
			c += "+dirty"
		}
		parts = append(parts, c)
	} else if b.Dirty {
		parts = append(parts, "dirty")
	}
	detail := strings.Join(parts, " ")
	if b.Branch != "" {
		detail += ", " + b.Branch
	}
	return fmt.Sprintf("%s (%s)", v, detail)
}

var semverPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// CompareBuilds compares two build identities to detect strict upgrades vs
// downgrades. For identical base semver versions, a dev build is strictly newer
// than a release build (dev builds sit on top of the last cut release). Two dev
// builds sharing the same base semver are incomparable (returns 0, false) because
// divergent branches or dirty builds have no total order.
func CompareBuilds(a, b BuildIdentity) (int, bool) {
	order, ok := compareSemver(a.Version, b.Version)
	if !ok {
		return 0, false
	}
	if order != 0 {
		return order, true
	}
	aDev, bDev := a.IsDev(), b.IsDev()
	switch {
	case !aDev && !bDev:
		return 0, true
	case aDev && !bDev:
		return 1, true
	case !aDev && bDev:
		return -1, true
	default:
		return 0, false
	}
}

func compareSemver(a, b string) (int, bool) {
	av, bv := semverPattern.FindStringSubmatch(strings.TrimSpace(a)), semverPattern.FindStringSubmatch(strings.TrimSpace(b))
	if av == nil || bv == nil {
		return 0, false
	}
	for _, v := range [][]string{av, bv} {
		for _, id := range strings.Split(v[4], ".") {
			if isNumeric(id) && len(id) > 1 && id[0] == '0' {
				return 0, false
			}
		}
	}
	for i := 1; i <= 3; i++ {
		if c := compareNumeric(av[i], bv[i]); c != 0 {
			return c, true
		}
	}
	if av[4] == bv[4] {
		return 0, true
	}
	if av[4] == "" {
		return 1, true
	}
	if bv[4] == "" {
		return -1, true
	}
	ap, bp := strings.Split(av[4], "."), strings.Split(bv[4], ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		an, bn := isNumeric(ap[i]), isNumeric(bp[i])
		if an && bn {
			if c := compareNumeric(ap[i], bp[i]); c != 0 {
				return c, true
			}
		} else if an {
			return -1, true
		} else if bn {
			return 1, true
		} else if c := strings.Compare(ap[i], bp[i]); c != 0 {
			return c, true
		}
	}
	if len(ap) < len(bp) {
		return -1, true
	}
	return 1, true
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func compareNumeric(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return strings.Compare(a, b)
}
