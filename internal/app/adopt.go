package app

import (
	"path/filepath"
	"strings"

	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// worktreeHolding is the Worktree of the Project at projectPath whose folder
// holds cwd, or "" when none does or it can't be adopted (#653):
//   - the main tree: it is the Project itself, never a Session's;
//   - a Worktree inside another Worktree's folder, such as a Claude Code
//     subagent's .claude/worktrees/agent-*: Claude Code deletes it when the
//     subagent ends.
//
// A Worktree the Agent has just made isn't in the cached list yet, so a miss
// reads git once more, unless cwd is inside the main tree, where nothing can
// be adopted.
func worktreeHolding(reg *project.Registry, projectPath, cwd string) string {
	if wt := holding(reg, projectPath, cwd); wt != "" || within(filepath.Clean(cwd), projectPath) {
		return wt
	}
	reg.Refresh()
	return holding(reg, projectPath, cwd)
}

// within reports whether path is dir or lies inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func holding(reg *project.Registry, projectPath, cwd string) string {
	p, ok := reg.Get(projectPath)
	if !ok {
		return ""
	}
	cwd = filepath.Clean(cwd)
	var best worktree.Worktree
	for _, w := range p.Worktrees {
		if !w.Missing && within(cwd, w.Path) && len(w.Path) > len(best.Path) {
			best = w
		}
	}
	if best.Path == "" || best.Main {
		return ""
	}
	for _, w := range p.Worktrees {
		if w.Path != best.Path && within(best.Path, w.Path) {
			return "" // nested in another Worktree
		}
	}
	return best.Path
}
