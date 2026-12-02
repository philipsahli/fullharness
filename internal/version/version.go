// Package version reads fh's Release channel from its version string
// (ADR 0011): there is no setting, so the version a build was stamped with
// is the only thing that says which releases an installed fh follows.
package version

import "regexp"

// Channel is a Release channel, or None for a build that follows no
// releases.
type Channel string

const (
	// Stable follows normal releases (tags like v0.3.0).
	Stable Channel = "stable"
	// Beta follows prereleases (tags like v0.3.0-beta.2) and normal releases.
	Beta Channel = "beta"
	// None is a source build: it was not installed from a release, so no
	// release is its update.
	None Channel = ""
)

// releaseTag matches a release's version: the tag without its v, as
// GoReleaser stamps a release (README, Releasing), or with it, as make build
// stamps a build on a tagged commit. The prerelease part allows no hyphen and must start with a letter, which keeps out what
// git describe appends between tags ("-69-gbe55a39") and GoReleaser's
// snapshot builds ("-SNAPSHOT-be55a39"): both are source builds, and semver
// alone would read them as prereleases. The price is that a beta tag must
// have the shape v0.3.0-beta.2 (ADR 0011); v0.3.0-beta-2 reads as no release.
// The groups are the three numbers and the prerelease part; Newest orders
// releases by them.
var releaseTag = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([A-Za-z][0-9A-Za-z]*(?:\.[0-9A-Za-z]+)*))?$`)

// pre is the prerelease part's index in a releaseTag match.
const pre = 4

// ChannelOf returns the Release channel of the fh that reports version v: Beta
// for a release with a prerelease suffix, Stable for any other release, and
// None for a source build ("dev", a git describe between tags, a commit) or
// a string that is no version.
func ChannelOf(v string) Channel {
	m := releaseTag.FindStringSubmatch(v)
	switch {
	case m == nil:
		return None
	case m[pre] == "":
		return Stable
	case m[pre] == "dirty":
		// git describe --dirty on a release tag with uncommitted changes
		// (make build): the code is not that release's.
		return None
	default:
		return Beta
	}
}
