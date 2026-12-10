package app

import (
	"path/filepath"
	"strings"

	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// worktreeHolding is the Worktree of the Project at projectPath whose folder
// holds cwd, or "" when none does (#653). The main tree never counts: it is
// the Project itself, never a Session's to adopt. The innermost Worktree
// wins, so a Claude Code subagent's .claude/worktrees/agent-* is its own
// Worktree, not the one around it. A Worktree the Agent has just made isn't
// in the cached list yet, so a miss reads git once more.
func worktreeHolding(reg *project.Registry, projectPath, cwd string) string {
	if wt := holding(reg, projectPath, cwd); wt != "" {
		return wt
	}
	reg.Refresh()
	return holding(reg, projectPath, cwd)
}

func holding(reg *project.Registry, projectPath, cwd string) string {
	p, ok := reg.Get(projectPath)
	if !ok {
		return ""
	}
	cwd = filepath.Clean(cwd)
	var best worktree.Worktree
	for _, w := range p.Worktrees {
		if w.Missing || (cwd != w.Path && !strings.HasPrefix(cwd, w.Path+string(filepath.Separator))) {
			continue
		}
		if len(w.Path) > len(best.Path) {
			best = w
		}
	}
	if best.Main {
		return ""
	}
	return best.Path
}
