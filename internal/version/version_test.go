package version_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/version"
)

func TestChannelOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, version string
		want          version.Channel
	}{
		// Releases: the tag as git has it (make build on a tagged commit),
		// and without its v, as GoReleaser stamps a release.
		{"release tag", "v0.3.0", version.Stable},
		{"release as GoReleaser stamps it", "0.3.0", version.Stable},
		{"release with large numbers", "v10.20.30", version.Stable},
		{"beta tag", "v0.3.0-beta.2", version.Beta},
		{"beta as GoReleaser stamps it", "0.3.0-beta.2", version.Beta},
		{"release candidate", "v1.0.0-rc.1", version.Beta},
		{"prerelease without a number", "v0.3.0-alpha", version.Beta},

		// Source builds.
		{"go build without a stamp", "dev", version.None},
		{"empty", "", version.None},
		{"commits after a release tag", "v0.2.2-69-gbe55a39", version.None},
		{"commits after a beta tag", "v0.3.0-beta.2-5-gbe55a39", version.None},
		{"uncommitted changes on a release tag", "v0.3.0-dirty", version.None},
		{"uncommitted changes on a beta tag", "v0.3.0-beta.2-dirty", version.None},
		{"uncommitted changes after a tag", "v0.2.2-69-gbe55a39-dirty", version.None},
		{"a commit with no tag in reach", "be55a39", version.None},
		{"GoReleaser snapshot", "0.2.3-SNAPSHOT-be55a39", version.None},
		{"prerelease with a hyphen in place of the dot", "v0.3.0-beta-2", version.None},

		// Malformed.
		{"two numbers", "v0.3", version.None},
		{"four numbers", "v0.3.0.1", version.None},
		{"a letter in a number", "v0.x.0", version.None},
		{"empty prerelease", "v0.3.0-", version.None},
		{"empty prerelease part", "v0.3.0-beta..2", version.None},
		{"build metadata", "v0.3.0+build.5", version.None},
		{"text around a release", "fh v0.3.0", version.None},
		{"space after a release", "v0.3.0 ", version.None},
		{"capital V", "V0.3.0", version.None},
		{"only a v", "v", version.None},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := version.ChannelOf(tt.version); got != tt.want {
				t.Errorf("ChannelOf(%q) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}
