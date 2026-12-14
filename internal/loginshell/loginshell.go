// Package loginshell reads the variables fh needs from the user's login
// shell. An app started from Finder, the Dock or Spotlight gets launchd's
// environment, not the one the shell's start files (.zprofile, .zshrc)
// build, and no API returns the latter.
package loginshell

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/proc"
)

// Vars are the variables taken from the login shell: PATH, so fh finds the
// Agent CLIs and gh, and the proxy variables, so gh and the Agents reach
// GitHub on a network that only allows a proxy (#719). Go's and curl's
// clients read both cases.
var Vars = []string{
	"PATH",
	"https_proxy", "HTTPS_PROXY",
	"http_proxy", "HTTP_PROXY",
	"all_proxy", "ALL_PROXY",
	"no_proxy", "NO_PROXY",
}

// marker is printed before the variables, so lines the start files print
// are not read as variables.
const marker = "--- fh login shell env ---"

// Read runs shell as an interactive login shell and returns the Vars it
// sets. It fails when the shell fails or sets no absolute PATH.
func Read(ctx context.Context, shell string) (map[string]string, error) {
	// The shell prints only Vars: its output goes through a file
	// (proc.Run), and start files often export tokens. Full paths, so an
	// alias from .zshrc doesn't change env or grep; --color=never, as
	// macOS grep reads GREP_OPTIONS, which a start file may set.
	script := "printf '\\n%s\\n' '" + marker + "'; /usr/bin/env | /usr/bin/grep --color=never -E '^(" + strings.Join(Vars, "|") + ")='"
	cmd := exec.CommandContext(ctx, shell, "-ilc", script)
	// proc.Run: a start file may leave a child (an ssh-agent) holding the
	// output open after the shell exited.
	out, _, err := proc.Run(cmd, "")
	if err != nil {
		return nil, err
	}
	vars := pick(string(out))
	if !strings.HasPrefix(vars["PATH"], "/") {
		return nil, fmt.Errorf("no absolute PATH in its env (PATH=%q)", vars["PATH"])
	}
	return vars, nil
}

// pick returns the Vars set in the output after the last marker line.
func pick(out string) map[string]string {
	vars := map[string]string{}
	i := strings.LastIndex(out, "\n"+marker+"\n")
	if i < 0 {
		return vars
	}
	for _, line := range strings.Split(out[i+len(marker)+2:], "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && slices.Contains(Vars, k) {
			vars[k] = v
		}
	}
	return vars
}
