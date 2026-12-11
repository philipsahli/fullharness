package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/philipsahli/fullharness/internal/fileutil"
)

// launchFileName holds the running instance's port and token, so a second
// fh launch can open an authorised tab instead of starting another server.
// It contains the token, so it is written with mode 0600.
const launchFileName = "launch.json"

// Launch is what launch.json says about the fh that runs for a folder: its
// process, its port on 127.0.0.1 and its launch token.
type Launch struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func readLaunchFile(dir string) (Launch, bool) {
	var li Launch
	b, err := os.ReadFile(filepath.Join(dir, launchFileName))
	if err != nil {
		return li, false
	}
	if json.Unmarshal(b, &li) != nil || li.Port == 0 || li.Token == "" {
		return li, false
	}
	return li, true
}

// ReadLaunch returns dir's launch.json, for a client next to fh such as
// fh watch (#707). ok is false when there is no such file; the fh it names
// may have stopped without removing it (Launch.Answers tells).
func ReadLaunch(dir string) (Launch, bool) {
	return readLaunchFile(dir)
}

func writeLaunchFile(dir string, li Launch) error {
	b, err := json.Marshal(li)
	if err != nil {
		return err
	}
	return fileutil.WriteAtomic(filepath.Join(dir, launchFileName), b)
}

// removeLaunchFile removes the launch file only if it still describes this
// instance, so closing a stale instance never deletes a newer one's file.
func removeLaunchFile(dir, token string) error {
	li, ok := readLaunchFile(dir)
	if !ok || li.Token != token {
		return nil
	}
	err := os.Remove(filepath.Join(dir, launchFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Answers reports whether the fh in li still answers with its token. A
// launch file left behind by a crashed fh fails this check.
func (li Launch) Answers() bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/state?token=%s", li.Port, li.Token))
	if err != nil {
		return false
	}
	_ = resp.Body.Close() // only the status matters
	return resp.StatusCode == http.StatusOK
}

func authURL(port int, token string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/auth?token=%s", port, token)
}
