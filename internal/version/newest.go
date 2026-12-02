package version

import (
	"cmp"
	"strings"
)

// Release is one release as the Releases server lists it.
type Release struct {
	// Tag is the release's git tag, such as v0.3.0 or v0.3.0-beta.2.
	Tag string
	// Prerelease is what GitHub says of the release. GoReleaser sets it for
	// a prerelease tag; a maintainer can set it by hand on any release.
	Prerelease bool
}

// Newest returns the tag of the newest release that the fh reporting version
// current would update to, and whether there is one. A stable fh follows
// normal releases; a beta fh follows prereleases and normal releases. A
// source build follows none. The newest is the highest version, not the
// first in the list: GitHub lists by date, and a patch of an older release
// can come out after a newer one.
//
// Versions compare as semver 2.0.0 says: the three numbers first, then a
// release after its own prereleases (0.3.0-beta.2 < 0.3.0), then the
// prerelease parts one by one, numbers as numbers (beta.9 < beta.10).
func Newest(current string, releases []Release) (tag string, ok bool) {
	channel := ChannelOf(current)
	if channel == None {
		return "", false
	}
	best := releaseTag.FindStringSubmatch(current)
	for _, r := range releases {
		of := ChannelOf(r.Tag)
		if of == None || (channel == Stable && (of == Beta || r.Prerelease)) {
			continue
		}
		if m := releaseTag.FindStringSubmatch(r.Tag); compare(m, best) > 0 {
			best, tag = m, r.Tag
		}
	}
	return tag, tag != ""
}

// compare orders two releaseTag matches: negative when a is older than b.
func compare(a, b []string) int {
	for i := 1; i < pre; i++ {
		if c := compareNumbers(a[i], b[i]); c != 0 {
			return c
		}
	}
	switch {
	case a[pre] == b[pre]:
		return 0
	case a[pre] == "":
		return 1 // the release itself comes after its prereleases
	case b[pre] == "":
		return -1
	}
	as, bs := strings.Split(a[pre], "."), strings.Split(b[pre], ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, bn := isNumber(as[i]), isNumber(bs[i])
		var c int
		switch {
		case an && bn:
			c = compareNumbers(as[i], bs[i])
		case an:
			c = -1 // a number comes before text
		case bn:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// compareNumbers orders two strings of digits by value. It never converts
// them, so a number too long for an int still compares right.
func compareNumbers(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func isNumber(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}
