package app_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// fh status (#662, ADR 0031): a reader next to fh, such as a terminal or a
// coding agent, reads Autopilot's status over its own read-only route,
// with a credential fh writes for it. The credential is not the tab token:
// it opens that one route and no other.

// readerFile is what fh writes for local status readers.
type readerFile struct {
	Port       int    `json:"port"`
	Credential string `json:"credential"`
}

func readReaderFile(t *testing.T, dir string) readerFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "status-reader.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r readerFile
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.Port == 0 || r.Credential == "" {
		t.Fatalf("status-reader.json = %+v, want a port and a credential", r)
	}
	return r
}

// readerGet sends a GET with the read-only credential in the Authorization
// header, and also as ?token= and as the tab's cookie, so a route that
// takes the tab token in any of its forms would let it in.
func readerGet(t *testing.T, f *fh, path, credential string) int {
	t.Helper()
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req, err := http.NewRequest("GET", f.origin()+path+sep+"token="+credential, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	req.AddCookie(&http.Cookie{Name: "fh_token_" + f.launchURL().Port(), Value: credential})
	resp, err := noRedirectClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, resp)
	return resp.StatusCode
}

func TestTheStatusRouteAnswersOnlyTheReadOnlyCredential(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)
	r := readReaderFile(t, dir)
	if r.Credential == f.launchURL().Query().Get("token") {
		t.Fatal("the read-only credential is the tab token")
	}

	req, err := http.NewRequest("GET", f.origin()+"/api/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.Credential)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("status route with the credential: %d %s, want 200", resp.StatusCode, body)
	}

	// Without it: nothing, a wrong one, and the tab's own cookie.
	if code := get(t, noRedirectClient(t), f.origin()+"/api/status").StatusCode; code != http.StatusUnauthorized {
		t.Errorf("status route without a credential: %d, want 401", code)
	}
	req.Header.Set("Authorization", "Bearer not-the-credential")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if readBody(t, resp); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status route with a wrong credential: %d, want 401", resp.StatusCode)
	}
	if code := get(t, f.authorisedClient(), f.origin()+"/api/status").StatusCode; code != http.StatusUnauthorized {
		t.Errorf("status route with the tab's cookie: %d, want 401", code)
	}
}

func TestEveryOtherRouteRefusesTheReadOnlyCredential(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := startFh(t, dir)
	r := readReaderFile(t, dir)

	for _, path := range []string{
		"/api/state", "/api/running", "/api/autopilot/history", "/api/worktrees?project=x",
		"/api/board?project=x", "/api/roadmap?project=x", "/api/sessions/x/conversation", "/ws", "/",
	} {
		if code := readerGet(t, f, path, r.Credential); code != http.StatusUnauthorized {
			t.Errorf("GET %s with the read-only credential: %d, want 401", path, code)
		}
	}
	// A command: the credential with fh's own Origin.
	req, err := http.NewRequest("POST", f.origin()+"/api/projects/refresh?token="+r.Credential, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.origin())
	req.Header.Set("Authorization", "Bearer "+r.Credential)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if readBody(t, resp); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /api/projects/refresh with the read-only credential: %d, want 401", resp.StatusCode)
	}
}

func TestStatusSaysWhenNoFhRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	var out bytes.Buffer
	err := app.PrintStatus(dir, &out, false)
	if !errors.Is(err, app.ErrNotRunning) {
		t.Fatalf("no fh ever ran: err %v, want ErrNotRunning", err)
	}

	// An fh that ran and stopped, and one that left its file behind.
	f := startFh(t, dir)
	r := readReaderFile(t, dir)
	f.stop()
	if err := app.PrintStatus(dir, &out, false); !errors.Is(err, app.ErrNotRunning) {
		t.Errorf("after fh stopped: err %v, want ErrNotRunning", err)
	}
	b, _ := json.Marshal(r)
	writeFile(t, filepath.Join(dir, "status-reader.json"), string(b))
	if err := app.PrintStatus(dir, &out, false); !errors.Is(err, app.ErrNotRunning) {
		t.Errorf("a file left by a crashed fh: err %v, want ErrNotRunning", err)
	}
	if out.Len() != 0 {
		t.Errorf("printed %q with no fh running", out.String())
	}
}

// fh status prints what the Roadmap card shows: login's turn runs and holds
// the Project, so search is idle, busy with login. The test waits for that
// status in a tab first, then reads it from fh status.
func TestStatusPrintsWhatTheRoadmapCardShows(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "Opened a PR."}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilotTurns(c, repo, 1)
	login := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := login["link"].(map[string]any); link["feature"] != "login" {
		t.Fatalf("Autopilot started %v first, want login", link)
	}
	t.Cleanup(func() { openWorktreeGate(t, login) })
	waitIdleReason(t, tab, "search", "project-busy")
	// The event that made search busy may predate login's running status.
	if st := snapshotStatus(t, f, c, "login"); st["kind"] != "running" {
		waitStatus(t, tab, "login", "running")
	}
	f.waitAutopilotState(c, login["id"].(string), "working")

	var out bytes.Buffer
	if err := app.PrintStatus(f.opts.Dir, &out, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"shop  Autopilot on",
		"#login Login: Running /implement · #01\n",
		"#search Search: Idle · Project busy with #login\n",
		"running in " + login["worktree"].(string),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("fh status printed\n%s\nwant a line with %q", text, want)
		}
	}

	out.Reset()
	if err := app.PrintStatus(f.opts.Dir, &out, true); err != nil {
		t.Fatal(err)
	}
	var rep app.StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("fh status --json printed %q: %v", out.String(), err)
	}
	if len(rep.Projects) != 1 || len(rep.Projects[0].Features) != 2 || len(rep.Projects[0].Sessions) != 1 {
		t.Fatalf("fh status --json = %+v, want shop with login, search and login's Session", rep)
	}
	for _, sf := range rep.Projects[0].Features {
		if sf.Feature == "search" && (sf.Kind != "idle" || sf.Why == nil || sf.Why.Reason != "project-busy" || sf.Text != "Idle · Project busy with #login") {
			t.Errorf("search in --json = %+v, want idle, busy with login", sf)
		}
	}
	if s := rep.Projects[0].Sessions[0]; s.ID != login["id"] || s.State != "running" {
		t.Errorf("Session in --json = %+v, want login's, running", s)
	}
}
