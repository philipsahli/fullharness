package app_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A client next to fh, such as fh watch (Spec #705), reads the launch token
// from launch.json and sends it as "Authorization: Bearer <token>" (#706, ADR
// 0031 amendment). It sends no Origin: that header is what a browser adds,
// and a browser never adds this credential by itself. The cookie-plus-Origin
// checks for tabs are in auth_test.go; TestCommandsFromAnotherOriginAreRejected
// covers a cookie POST from a foreign Origin.

// launchToken is the token fh wrote to launch.json in dir.
func launchToken(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "launch.json"))
	if err != nil {
		t.Fatal(err)
	}
	var li struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &li); err != nil {
		t.Fatal(err)
	}
	if li.Token == "" {
		t.Fatalf("launch.json %s has no token", b)
	}
	return li.Token
}

// bearerDo sends method path with "Authorization: Bearer <credential>" when
// credential is not empty, no Origin and no cookie, and returns the status.
func bearerDo(t *testing.T, f *fh, method, path, credential string) int {
	t.Helper()
	req, err := http.NewRequest(method, f.origin()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	resp, err := noRedirectClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, resp)
	return resp.StatusCode
}

func TestABearerCommandWithoutOriginPasses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)

	if code := bearerDo(t, f, "POST", "/api/projects/refresh", launchToken(t, dir)); code != http.StatusNoContent {
		t.Fatalf("POST /api/projects/refresh with the Bearer launch token and no Origin: %d, want 204", code)
	}
}

func TestABearerReadPasses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)

	if code := bearerDo(t, f, "GET", "/api/state", launchToken(t, dir)); code != http.StatusOK {
		t.Fatalf("GET /api/state with the Bearer launch token: %d, want 200", code)
	}
}

func TestACommandWithoutTheTokenFails(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())

	if code := bearerDo(t, f, "POST", "/api/projects/refresh", ""); code != http.StatusUnauthorized {
		t.Fatalf("POST /api/projects/refresh with no credential and no Origin: %d, want 401", code)
	}
}

func TestAWrongBearerTokenFails(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())

	if code := bearerDo(t, f, "POST", "/api/projects/refresh", "not-the-token"); code != http.StatusUnauthorized {
		t.Errorf("POST with a wrong Bearer token: %d, want 401", code)
	}
	if code := bearerDo(t, f, "GET", "/api/state", "not-the-token"); code != http.StatusUnauthorized {
		t.Errorf("GET with a wrong Bearer token: %d, want 401", code)
	}
}

// A wrong header credential is refused even next to a good cookie and
// Origin: the header says which credential the client means.
func TestAWrongBearerTokenFailsNextToAGoodCookie(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	req, err := http.NewRequest("POST", f.origin()+"/api/projects/refresh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.origin())
	req.Header.Set("Authorization", "Bearer not-the-token")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if readBody(t, resp); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST with the tab's cookie and a wrong Bearer token: %d, want 401", resp.StatusCode)
	}
}

// ADR 0031: /api/status answers only its read-only credential, and the
// launch token in the header doesn't change that.
func TestTheStatusRouteRefusesTheBearerLaunchToken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)

	if code := bearerDo(t, f, "GET", "/api/status", launchToken(t, dir)); code != http.StatusUnauthorized {
		t.Fatalf("GET /api/status with the Bearer launch token: %d, want 401", code)
	}
}

func TestTheEventChannelOpensWithTheBearerTokenAndNoOrigin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)
	c := noRedirectClient(t)

	conn, status, err := f.dialWSPathWith(c, "", "/ws", http.Header{"Authorization": {"Bearer " + launchToken(t, dir)}})
	if err != nil {
		t.Fatalf("dial /ws with the Bearer launch token: status %d, %v", status, err)
	}
	if ev := readEvent(t, conn); ev["type"] != "snapshot" {
		t.Errorf("first event %v, want a snapshot", ev["type"])
	}

	if _, status, err := f.dialWSPathWith(c, "", "/ws", http.Header{"Authorization": {"Bearer not-the-token"}}); err == nil || status != http.StatusUnauthorized {
		t.Errorf("dial /ws with a wrong Bearer token: status %d, err %v, want 401", status, err)
	}
	if _, status, err := f.dialWSPathWith(c, "", "/ws", nil); err == nil || status != http.StatusUnauthorized {
		t.Errorf("dial /ws with no credential: status %d, err %v, want 401", status, err)
	}
}
