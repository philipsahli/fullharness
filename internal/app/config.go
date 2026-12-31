package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/classify"
)

const configFileName = "config.toml"

// config is the user's config.toml. Later tickets add Projects, Agent
// definitions and the scan folder.
type config struct {
	Port *int `toml:"port"`
	// ScanFolder is where Add Project looks for repos to suggest, for
	// example "~/work".
	ScanFolder string `toml:"scan_folder"`
	// Agents overrides or adds Agent definitions ([agents.<id>]).
	Agents map[string]agent.Override `toml:"agents"`
	// Classifier sets the turn-end classifier's Provider (ADR-0010).
	Classifier classifierConfig `toml:"classifier"`
	// UpdateCheck = false stops fh from asking GitHub for newer releases, so
	// it shows no Update notice (#390). Unset means it asks.
	UpdateCheck *bool `toml:"update_check"`
	// ScopeCheck = true checks each message the user types into a Session
	// with a Purpose before fh sends it, with the [classifier] command
	// (#574, ADR 0028). Unset or false, or no [classifier] table, checks
	// nothing.
	ScopeCheck bool `toml:"scope_check"`
	// Autopilot caps Autopilot across all Projects (ADR-0020).
	Autopilot autopilotConfig `toml:"autopilot"`
}

// defaultMaxTurns is max_turns when config.toml doesn't set it: more than
// one Project's default 2, and still light on one machine (ADR-0020).
const defaultMaxTurns = 3

// autopilotConfig is [autopilot].
type autopilotConfig struct {
	// MaxTurns is how many Autopilot turns run at once across all Projects,
	// at least 1. A pointer tells a missing key from a 0, which is an error.
	MaxTurns *int `toml:"max_turns"`
}

func (c autopilotConfig) maxTurns() int {
	if c.MaxTurns == nil {
		return defaultMaxTurns
	}
	return *c.MaxTurns
}

// classifierConfig is [classifier]. Command runs with the Agent's last
// message on stdin and prints what `claude -p --output-format json` prints;
// unset, it is classify.DefaultCommand. Name is what the replay set records
// it as, so measurements of two Providers stay apart.
type classifierConfig struct {
	Name    string   `toml:"name"`
	Command []string `toml:"command"`
	// set: config.toml has a [classifier] table. The Scope check runs only
	// with it (#572, #574); the Scope check's replay reports it. The
	// turn-end call falls back to the default command without it.
	set bool
}

// ClassifierProvider returns the classifier Provider config.toml in dir
// sets, and whether it has a [classifier] table at all. The Scope check's
// replay (scripts/scopereplay) uses it.
func ClassifierProvider(dir string) (classify.Provider, bool, error) {
	c, err := loadConfig(dir)
	if err != nil {
		return nil, false, err
	}
	return c.Classifier.provider(), c.Classifier.set, nil
}

// provider returns the configured Provider.
func (c classifierConfig) provider() classify.Provider {
	if len(c.Command) == 0 {
		return classify.NewClaude()
	}
	name := c.Name
	if name == "" {
		name = strings.Join(c.Command, " ")
	}
	return classify.NewCommand(name, c.Command)
}

// DefaultDir is the folder fh keeps its config and state in when the user
// names none: ~/.config/fullharness.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "fullharness"), nil
}

// loadConfig reads config.toml from dir. A missing file is an empty config.
func loadConfig(dir string) (config, error) {
	var c config
	path := filepath.Join(dir, configFileName)
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return config{}, nil
		}
		return config{}, fmt.Errorf("read %s: %w", path, err)
	}
	c.Classifier.set = md.IsDefined("classifier")
	if n := c.Autopilot.maxTurns(); n < 1 {
		return config{}, fmt.Errorf("read %s: max_turns under [autopilot] must be at least 1, not %d", path, n)
	}
	if rest, ok := strings.CutPrefix(c.ScanFolder, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return config{}, err
		}
		c.ScanFolder = filepath.Join(home, rest)
	}
	return c, nil
}
