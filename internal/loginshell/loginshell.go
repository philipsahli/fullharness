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

// Marker is printed before env, so lines the start files print are not
// read as variables.
const Marker = "--- fh login shell env ---"

// Read runs shell as an interactive login shell and returns the Vars it
// sets. It fails when the shell fails or sets no absolute PATH.
func Read(ctx context.Context, shell string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, shell, "-ilc", "printf '\\n%s\\n' '"+Marker+"'; env")
	// proc.Run: a start file may leave a child (an ssh-agent) holding the
	// output open after the shell exited.
	out, _, err := proc.Run(cmd, "")
	if err != nil {
		return nil, err
	}
	vars := Pick(string(out))
	if !strings.HasPrefix(vars["PATH"], "/") {
		return nil, fmt.Errorf("no absolute PATH in its env (PATH=%q)", vars["PATH"])
	}
	return vars, nil
}

// Pick returns the Vars set in the env output after the last Marker line.
// A value with a newline is cut at it; none of Vars holds one.
func Pick(out string) map[string]string {
	vars := map[string]string{}
	i := strings.LastIndex(out, "\n"+Marker+"\n")
	if i < 0 {
		return vars
	}
	for _, line := range strings.Split(out[i+len(Marker)+2:], "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && slices.Contains(Vars, k) {
			vars[k] = v
		}
	}
	return vars
}
