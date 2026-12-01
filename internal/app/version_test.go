package app_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// The snapshot carries fh's version and the Release channel fh reads from it
// (ADR 0011). The UI shows both, and the Update notice follows the channel.
func TestSnapshotCarriesTheVersionAndItsReleaseChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, version string
		wantVersion   string
		wantChannel   string
	}{
		{"a release is on the stable channel", "v0.3.0", "v0.3.0", "stable"},
		{"a prerelease is on the beta channel", "v0.3.0-beta.2", "v0.3.0-beta.2", "beta"},
		{"a build between tags has no channel", "v0.2.2-69-gbe55a39", "v0.2.2-69-gbe55a39", ""},
		{"a build without a version says dev and has no channel", "", "dev", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := startFhWith(t, app.Options{Dir: t.TempDir(), Port: new(int), Version: tt.version})

			snap := f.state(f.authorisedClient())

			if snap["version"] != tt.wantVersion {
				t.Errorf("snapshot version = %v, want %q", snap["version"], tt.wantVersion)
			}
			if snap["channel"] != tt.wantChannel {
				t.Errorf("snapshot channel = %v, want %q", snap["channel"], tt.wantChannel)
			}
		})
	}
}

// A tab gets the version from the snapshot the event channel opens with, the
// only place the UI reads it.
func TestEventChannelSnapshotCarriesTheVersion(t *testing.T) {
	t.Parallel()
	f := startFhWith(t, app.Options{Dir: t.TempDir(), Port: new(int), Version: "v0.3.0-beta.2"})

	conn, status, err := f.dialWS(f.authorisedClient(), f.origin())
	if err != nil {
		t.Fatalf("dial: status %d: %v", status, err)
	}
	snap := readEvent(t, conn)

	if snap["version"] != "v0.3.0-beta.2" || snap["channel"] != "beta" {
		t.Errorf("snapshot version %v on channel %v, want v0.3.0-beta.2 on beta", snap["version"], snap["channel"])
	}
}
