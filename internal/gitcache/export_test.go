package gitcache

import (
	"testing"
	"time"
)

// SetNow makes Get read the time from f until the test ends, so a test can
// pass MaxAge without waiting for it. A test that calls it must not run in
// parallel: the clock is shared by the whole package.
func SetNow(t testing.TB, f func() time.Time) {
	t.Helper()
	old := now
	now = f
	t.Cleanup(func() { now = old })
}
