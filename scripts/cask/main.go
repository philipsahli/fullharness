// Command cask writes the Homebrew cask that installs fh.app from a release's
// DMG (#394): Casks/fh.rb for a stable release, Casks/fh@beta.rb for a beta
// one (ADR 0011). release.yml runs it in a checkout of philipsahli/homebrew-tap
// after GoReleaser has published the release:
//
//	go run ./scripts/cask -version 0.3.0 -dmg bin/release/fh_0.3.0.dmg -tap tap
//
// GoReleaser's homebrew_casks can't write these casks: in v2.20.3 it takes
// url and sha256 only from the build's archives and binaries
// (internal/pipe/cask/cask.go), not from a DMG added with extra_files, and its
// template has no app stanza.
package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/philipsahli/fullharness/internal/version"
)

//go:embed cask.rb.tmpl
var caskTmpl string

// [[ ]] because Homebrew's install steps use {{appdir}} itself.
var cask = template.Must(template.New("cask").Delims("[[", "]]").Parse(caskTmpl))

func main() {
	v := flag.String("version", "", "the release's version, with or without the v")
	dmg := flag.String("dmg", "", "the release's DMG, for its sha256")
	tap := flag.String("tap", ".", "the checkout of the tap repo")
	flag.Parse()
	path, err := Run(*v, *dmg, *tap)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cask:", err)
		os.Exit(1)
	}
	fmt.Println(path)
}

// caskData fills cask.rb.tmpl.
type caskData struct {
	Name        string // the cask's token, fh or fh@beta
	Conflicting string // the other channel's cask, which can't be installed beside it
	Version     string
	SHA256      string // of the DMG
}

// Run writes the cask for release v with the DMG at dmg into tap/Casks and
// returns the file's path.
func Run(v, dmg, tap string) (string, error) {
	v = strings.TrimPrefix(v, "v")
	name, conflicting := "fh", "fh@beta"
	switch version.ChannelOf(v) {
	case version.Stable:
	case version.Beta:
		name, conflicting = conflicting, name
	default:
		// A tag like v0.3.0-beta-2: GoReleaser publishes it as a prerelease,
		// but the fh it installs would follow no Release channel.
		return "", fmt.Errorf("%q is not a release version (docs/releasing.md)", v)
	}
	sum, err := sha256Of(dmg)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := cask.Execute(&b, caskData{
		Name: name, Conflicting: conflicting, Version: v, SHA256: sum,
	}); err != nil {
		return "", err
	}
	dir := filepath.Join(tap, "Casks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name+".rb")
	return path, os.WriteFile(path, b.Bytes(), 0o644)
}

func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read only: a failed close loses nothing
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
