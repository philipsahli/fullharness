package version_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/version"
)

func TestNewest(t *testing.T) {
	t.Parallel()
	// list marks a release as a prerelease when its tag is one, as GitHub
	// does for the releases GoReleaser publishes.
	list := func(tags ...string) []version.Release {
		var releases []version.Release
		for _, tag := range tags {
			releases = append(releases, version.Release{Tag: tag, Prerelease: version.ChannelOf(tag) == version.Beta})
		}
		return releases
	}
	tests := []struct {
		name, current string
		releases      []version.Release
		want          string // "" when no release is newer
	}{
		{"no releases", "v0.3.0", nil, ""},
		{"patch", "v0.3.0", list("v0.3.1"), "v0.3.1"},
		{"minor beats patch", "v0.3.0", list("v0.3.9", "v0.4.0"), "v0.4.0"},
		{"major beats minor", "v0.3.0", list("v0.99.0", "v1.0.0"), "v1.0.0"},
		{"numbers compare as numbers", "v0.9.0", list("v0.10.0"), "v0.10.0"},
		{"numbers too long for an int", "v0.3.0", list("v0.99999999999999999999.0", "v0.100000000000000000000.0"), "v0.100000000000000000000.0"},
		{"leading zeros", "v0.3.0", list("v0.03.0", "v0.004.0"), "v0.004.0"},
		{"older releases only", "v0.3.0", list("v0.2.9", "v0.1.0"), ""},
		{"the same release with and without the v", "0.3.0", list("v0.3.0"), ""},
		{"stable skips a prerelease tag", "v0.3.0", list("v0.4.0-beta.1"), ""},
		{"stable skips a normal tag GitHub marks as a prerelease", "v0.3.0", []version.Release{{Tag: "v0.4.0", Prerelease: true}}, ""},
		{"beta takes it", "v0.3.0-beta.1", []version.Release{{Tag: "v0.4.0", Prerelease: true}}, "v0.4.0"},
		{"a release is newer than its prereleases", "v0.3.0-rc.1", list("v0.3.0"), "v0.3.0"},
		{"a prerelease is older than its release", "v0.3.0-beta.1", list("v0.3.0-beta.2", "v0.3.0"), "v0.3.0"},
		{"prerelease numbers compare as numbers", "v0.3.0-beta.9", list("v0.3.0-beta.10"), "v0.3.0-beta.10"},
		{"prerelease names compare as text", "v0.3.0-alpha.5", list("v0.3.0-beta.1"), "v0.3.0-beta.1"},
		{"rc after beta", "v0.3.0-beta.5", list("v0.3.0-rc.1"), "v0.3.0-rc.1"},
		{"beta is not newer than rc", "v0.3.0-rc.1", list("v0.3.0-beta.5"), ""},
		{"more prerelease parts are newer", "v0.3.0-beta", list("v0.3.0-beta.1"), "v0.3.0-beta.1"},
		{"a number part is older than a text part", "v0.3.0-beta.1", list("v0.3.0-beta.x"), "v0.3.0-beta.x"},
		{"a tag that is no release", "v0.3.0", list("nightly", "v0.4.0-12-gbe55a39", "latest"), ""},
		{"a source build follows no release", "v0.2.2-69-gbe55a39", list("v9.0.0"), ""},
		{"dev follows no release", "dev", list("v9.0.0"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := version.Newest(tt.current, tt.releases)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("Newest(%q, %v) = %q, %v; want %q", tt.current, tt.releases, got, ok, tt.want)
			}
		})
	}
}
