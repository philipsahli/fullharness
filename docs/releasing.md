# Releasing

Pushing a version tag runs [`.github/workflows/release.yml`](../.github/workflows/release.yml). GoReleaser ([`.goreleaser.yaml`](../.goreleaser.yaml)) then:

- builds `fh` for Apple Silicon and Intel;
- runs `make dmg`, which packs `fh.app` for both into `fh_<version>.dmg`;
- attaches both archives, the DMG and `checksums.txt` to a GitHub Release.

Then [`scripts/cask`](../scripts/cask/main.go) writes the cask for the tag's Release channel into [`philipsahli/homebrew-tap`](https://github.com/philipsahli/homebrew-tap), and the workflow pushes it. The cask installs `fh.app` from the DMG and links `fh.app/Contents/MacOS/fh` as the `fh` command. GoReleaser's own casks can't install from the DMG (see the end of `.goreleaser.yaml`).

The binaries are unsigned in v1. Go's linker ad-hoc signs the Apple Silicon build, which is enough for it to run, and the cask removes the quarantine flag from `fh.app` on install.

The tag decides the [Release channel](../GLOSSARY.md#distribution):

| Release | Tag | What the tag does |
| --- | --- | --- |
| Stable | `v0.3.0` | A normal GitHub Release, which becomes "latest". The `fh` cask moves to it. |
| Beta | `v0.3.0-beta.2` | A GitHub prerelease. The `fh@beta` cask moves to it; "latest" and the `fh` cask stay on the last stable release. |

Write a beta tag as `-beta.N` with a dot. fh reads `v0.3.0-beta-2` as a source build, which has no Release channel ([ADR 0011](adr/0011-macos-app-wails-brew-updates.md)). GoReleaser still publishes such a tag as a prerelease, but the cask step then fails and writes no cask: delete that release and its tag.

The tag starts with `v`; the version that fh reports and the DMG's name leave it out: the tag `v0.3.0-beta.2` gives `fh 0.3.0-beta.2` and `fh_0.3.0-beta.2.dmg`.

To try the release build without a tag, run GoReleaser as a snapshot on your Mac. It uploads nothing:

```bash
goreleaser release --snapshot --clean
ls dist/*.tar.gz bin/release/*.dmg
# bin/release/fh_0.2.2-SNAPSHOT-f655c0d.dmg  dist/fh_darwin_amd64.tar.gz  dist/fh_darwin_arm64.tar.gz
cat dist/checksums.txt   # one line for the DMG and one for each archive
```

To see the cask a release would get, run `scripts/cask` on the newest snapshot DMG with a release version. It refuses the snapshot's own version, which has no Release channel. `.fh/` is ignored by git:

```bash
go run ./scripts/cask -version 0.3.0-beta.1 -dmg "$(ls -t bin/release/fh_*-SNAPSHOT-*.dmg | head -n 1)" -tap .fh/scratch/tap
# .fh/scratch/tap/Casks/fh@beta.rb
```

Before each release, on your Mac:

1. Check that CI is green on `main`. The STATUS column must show `✓`:

   ```bash
   gh run list --workflow ci.yml --branch main --limit 1
   # STATUS  TITLE           WORKFLOW  BRANCH  EVENT  ID           ELAPSED  AGE
   # ✓       Merge PRs f...  CI        main    push   45144662355  2m29s    about 3 hours ago
   ```

2. Log in to Claude Code, Copilot CLI and OpenCode, and set a model in your OpenCode config (see [Agents](usage.md#agents)).
3. Run `make smoke` from `main`. It must end with `smoke: PASS`.
4. Tag and push. For a stable release:

   ```bash
   git tag v0.3.0 && git push origin v0.3.0
   # * [new tag]         v0.3.0 -> v0.3.0
   ```

   For a beta release:

   ```bash
   git tag v0.2.0-beta.1 && git push origin v0.2.0-beta.1
   # * [new tag]         v0.2.0-beta.1 -> v0.2.0-beta.1
   ```

5. Watch the release build until it completes with `success`:

   ```bash
   gh run watch $(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')
   # ...
   # ✓ Run Release (45144662355) completed with 'success'
   ```

6. Check the release. It must hold the DMG, and only a beta release says `true`:

   ```bash
   gh release view v0.3.0 --json isPrerelease,assets --jq '.isPrerelease, .assets[].name'
   # false
   # checksums.txt
   # fh_0.3.0.dmg
   # fh_darwin_amd64.tar.gz
   # fh_darwin_arm64.tar.gz
   ```

7. Check the install from the tag's cask: `fh` for a stable release, `fh@beta` for a beta. The version must be the tag without its `v`, and `fh` must open the window without a Gatekeeper prompt:

   ```bash
   brew update && brew install --cask philipsahli/tap/fh && fh --version
   # ...
   # 🍺  fh was successfully installed!
   # fh 0.3.0
   ```

   For a beta release:

   ```bash
   brew update && brew install --cask philipsahli/tap/fh@beta && fh --version
   # ...
   # 🍺  fh@beta was successfully installed!
   # fh 0.2.0-beta.1
   ```

`make smoke` runs the ACP spike's checks against each real Agent, in a fresh scratch git repo, using fh's built-in Agent definitions:

| Check | Passes when |
| --- | --- |
| 1 drive over ACP | A prompt gets the expected reply and ends with `end_turn`. |
| 2 slash skills | The scratch repo's skill is listed as a slash command and runs. |
| 3 permission and turn end | Asked to run a command, the Agent sends a permission request, then ends its turn. |
| 4 reopen | After the Agent restarts, `session/load` brings the conversation back. |
| 5 no fs/terminal | Checks 1–4 pass with no client capabilities, and the Agent asks for no `fs` or `terminal` calls. |
| 6 claude adapter | Check 1 passes through the pinned Claude Code ACP adapter. |
| 7 `.claude/skills/` loading | The skill in the scratch repo's `.claude/skills/` runs. |
| 8 `OPENCODE_PERMISSION` | OpenCode sends a permission request with only that variable telling it to ask. |
| 9 cancel and resend | A long turn, cancelled and the cancel resent every 200 ms as fh does, stops with `cancelled`, and the next prompt still runs. |

It spends real tokens and needs your logins, so CI never runs it ([ADR 0007](adr/0007-quality-gates.md)). Run one Agent with `go run ./scripts/smoke -agent opencode`. If a check fails after an Agent update, don't tag: file an issue with the output, and keep the Agent's stderr log, whose folder the last lines print.

One-time setup, before the first release:

- Create the public repo `philipsahli/homebrew-tap`.
- Add a fine-grained token with Contents read and write on that repo only, as the Actions secret `HOMEBREW_TAP_GITHUB_TOKEN` on this repo.

