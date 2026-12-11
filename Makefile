# make build: build the UI into web/dist, then a binary at bin/fh that embeds it.
# make app:   macOS only. bin/fh.app: fh in its own window with a menu-bar
#             icon (ADR 0011). The same cmd/fh, built with the tag "app",
#             which compiles in internal/desktop and Wails; needs cgo (Xcode
#             command-line tools). Open it with `open bin/fh.app`.
# make dmg:   macOS only. dist/fh_<version>.dmg: a universal fh.app (arm64 and
#             x86_64) next to a link to /Applications, packed with hdiutil
#             (ADR 0011). Builds on either kind of Mac; the Xcode
#             command-line tools compile both architectures.
# make dev:   Vite dev server on 127.0.0.1:5173 proxied to a Go server on
#             DEV_PORT, with its own state folder so it never touches a running fh.
#             scripts/devwatch rebuilds and restarts fh (--dev) on Go changes;
#             open tabs reload by themselves.
# make lint:  Go and UI linters, including the UI typecheck (ADR 0007). Versions
#             are pinned in tools/go.mod (Go) and web/package.json (UI).
# make test:  Go tests with the race detector (the API tests in internal/app),
#             and the UI's unit tests (vitest, web/src/*.test.ts).
# make load:  the 10-Session load test, without the race detector (ADR 0007).
#             make check runs it only in CI: it adds a second build and about
#             20 s, and a latency test means little on a busy dev Mac.
# make e2e:   Playwright smoke tests in Chromium against a fresh bin/fh. The
#             first run downloads Chromium; CI sets PLAYWRIGHT_INSTALL_FLAGS=--with-deps
#             to also install its system libraries on Linux.
# make e2e-visual: local pixel tests (ADR 0012): thirty-five screenshots each in light
#             and dark, against your own last baseline. Mac only, never in CI.
# make e2e-visual-update: take new baselines after a deliberate look change.
# make check: everything CI runs, but make load only in CI. Run it before
#             opening a PR. Its parts (Go lint, UI lint, test, e2e) run at
#             the same time; each prints its output whole when it ends, and
#             the last line names the ones that failed
#             (scripts/side-by-side.sh, ADR 0024). CHECK_JOBS=1 runs them one
#             after another.
#             make check and make stress take one lock for all Worktrees of
#             this repo, so only one of them runs at a time; the other prints
#             "waiting for another make check (pid N)" (scripts/one-at-a-time.sh).
#             CI skips the lock.
# make stress: the Go tests you added or changed against origin/main, under
#             -race -count=5 -cpu 1,2, to catch tests that fail on timing
#             (#134, #153). Run it before pushing a PR that adds or changes a
#             Go test. A change to other code runs nothing: CI stresses every
#             test nightly on main with STRESS_COUNT=20
#             (.github/workflows/stress.yml, ADR 0024). Not part of make
#             check. STRESS_PKGS=./... runs everything.
# make pr-base: fails when GITHUB_BASE_REF names a branch other than main.
#             CI runs it first in the required check jobs, so a PR stacked on
#             another branch shows a red check that wait-ci.sh and a human
#             see (scripts/pr-base.sh). GitHub enforces the check only for a
#             merge to main, so it can't stop the merge itself. Locally it
#             always passes.
# make smoke: the release smoke test against the real Claude Code, Copilot CLI
#             and OpenCode (scripts/smoke). Needs them installed and logged in,
#             spends real tokens, never runs in CI (ADR 0007). Run before tagging.
# make site:  the GitHub Pages site in dist/site: the landing page (site/) with
#             the design mockup as its demo. Open dist/site/index.html to look
#             at it; .github/workflows/pages.yml publishes it from main.

DEV_PORT ?= 4816
DEV_DIR  ?= $(CURDIR)/.dev
# Lint tools are built once per tools/go.mod + tools/go.sum into a folder named
# by their hash, so CI can cache them under that key: a go.sum-only change (most
# Dependabot PRs) reuses them instead of building golangci-lint from source
# (about 2 min). A folder name, not file times, decides freshness, because a
# cache restore and a fresh checkout leave times that make can't compare.
TOOLS_HASH := $(shell cat tools/go.mod tools/go.sum | shasum -a 256 | cut -c1-12)
TOOLS      := bin/tools/$(TOOLS_HASH)
PLAYWRIGHT_INSTALL_FLAGS ?=
STRESS_COUNT ?= 5
STRESS_CPU   ?= 1,2
# 1 runs the parts of make check one after another.
CHECK_JOBS   ?= 4

# VERSION is what a source build reports; GoReleaser sets its own at release.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
APP     := bin/fh.app
# The app build exists only on macOS, so only there do lint and test cover it.
UNAME   := $(shell uname -s)
# APP_MACOS is the oldest macOS fh.app runs on. The C parts, the link and the
# bundle's LSMinimumSystemVersion all take it from here; when they differ, the
# linker warns on every object that it "was built for newer macOS".
APP_MACOS := 14.0
APP_ENV   := CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=$(APP_MACOS) CGO_CFLAGS=-mmacosx-version-min=$(APP_MACOS) CGO_LDFLAGS=-mmacosx-version-min=$(APP_MACOS)
# What make app ships: "production" is Wails' own tag; without it the window
# has the web inspector. Lint and test use the same tags.
APP_TAGS  := app,production
# A bundle's version must be three numbers; a source build between tags says
# the last tag's.
APP_VERSION := $(shell echo "$(VERSION)" | grep -oE '^v?[0-9]+\.[0-9]+\.[0-9]+' | tr -d v || true)

.PHONY: ui build app dev lint lint-go lint-web check-prep test load stress stress-unlocked e2e e2e-bins e2e-visual e2e-visual-update check check-unlocked smoke scope-replay web-deps install site pr-base

web/node_modules: web/package-lock.json
	cd web && npm ci
	touch web/node_modules

web-deps: web/node_modules

# ui builds the UI into web/dist, which fh embeds. GoReleaser runs it too.
ui: web-deps
	cd web && npm run build
	touch web/dist/.gitkeep  # vite empties dist/; keep the placeholder go:embed needs

build: ui
	go build -ldflags "-X main.version=$(VERSION)" -o bin/fh ./cmd/fh

# app packs the window build of fh into a bundle by hand: a binary, an
# Info.plist and an icon are all a .app needs, so the wails3 CLI stays out of
# the toolchain. The ad-hoc signature is what lets an Apple Silicon
# Mac run the bundle at all; it is not a Developer ID (ADR 0011).
app: ui
	@[ "$(UNAME)" = Darwin ] || { echo "make app needs macOS"; exit 1; }
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources
	$(APP_ENV) go build -tags $(APP_TAGS) -trimpath -ldflags "-X main.version=$(VERSION)" -o $(APP)/Contents/MacOS/fh ./cmd/fh
	cp build/darwin/Info.plist $(APP)/Contents/Info.plist
	plutil -replace CFBundleShortVersionString -string "$(or $(APP_VERSION),0.0.0)" $(APP)/Contents/Info.plist
	plutil -replace CFBundleVersion -string "$(or $(APP_VERSION),0.0.0)" $(APP)/Contents/Info.plist
	plutil -replace LSMinimumSystemVersion -string "$(APP_MACOS)" $(APP)/Contents/Info.plist
	cp build/darwin/icon.icns $(APP)/Contents/Resources/icon.icns
	codesign --force --deep --sign - $(APP)
	@echo "built $(APP); open it with: open $(APP)"

# install copies fh onto PATH, to run it from source.
PREFIX ?= $(HOME)/.local/bin
install: build
	mkdir -p "$(PREFIX)"
	install -m 0755 bin/fh "$(PREFIX)/fh"
	@case ":$$PATH:" in *":$(PREFIX):"*) echo "installed $(PREFIX)/fh" ;; *) echo "installed $(PREFIX)/fh; $(PREFIX) is not on your PATH, add it to run fh" ;; esac

# dmg runs make app once per architecture, so one recipe says what a bundle
# is, then joins the two binaries with lipo. Both use the cgo backend of
# Wails: clang from the Xcode command-line tools builds x86_64 on Apple
# Silicon and arm64 on Intel, so the build needs no cross C toolchain, which
# was the one reason to try Wails' "purego" backend (ADR 0011).
#
# DMG_STAGE is under bin/ and the image under dist/; git ignores both.
# DMG_ROOT is the folder that becomes the image's content.
# The file name has the version without its "v", as GoReleaser names versions.
# dist/ is also GoReleaser's output folder, which `goreleaser --clean` empties:
# the release sets DMG to a path under bin/release/ (.goreleaser.yaml).
DMG_STAGE := bin/dmg
DMG_ROOT  := $(DMG_STAGE)/root
DMG       ?= dist/fh_$(patsubst v%,%,$(VERSION)).dmg

.PHONY: dmg
dmg: ui
	@[ "$(UNAME)" = Darwin ] || { echo "make dmg needs macOS"; exit 1; }
	rm -rf $(DMG_STAGE)
	# -o ui: this target built the UI already; both binaries embed that one build.
	# GOARCH as an argument, not in the environment: it then also wins over a
	# GOARCH given to make dmg itself.
	$(MAKE) --no-print-directory -o ui app APP=$(DMG_STAGE)/arm64/fh.app GOARCH=arm64
	$(MAKE) --no-print-directory -o ui app APP=$(DMG_STAGE)/amd64/fh.app GOARCH=amd64
	mkdir -p $(DMG_ROOT) $(dir $(DMG))
	cp -R $(DMG_STAGE)/arm64/fh.app $(DMG_ROOT)/fh.app
	lipo -create -output $(DMG_ROOT)/fh.app/Contents/MacOS/fh $(DMG_STAGE)/arm64/fh.app/Contents/MacOS/fh $(DMG_STAGE)/amd64/fh.app/Contents/MacOS/fh
	lipo $(DMG_ROOT)/fh.app/Contents/MacOS/fh -verify_arch arm64 x86_64
	# lipo changed the binary, so the signature copied with the bundle no longer matches it.
	codesign --force --deep --sign - $(DMG_ROOT)/fh.app
	codesign --verify --deep --strict $(DMG_ROOT)/fh.app
	# The link is what the user drags fh.app onto in the mounted image.
	ln -s /Applications $(DMG_ROOT)/Applications
	hdiutil create -volname fh -srcfolder $(DMG_ROOT) -format UDZO -ov $(DMG)
	@echo "built $(DMG)"

dev: web-deps
	@trap 'kill 0' EXIT; \
	(cd web && FH_PORT=$(DEV_PORT) npm run dev) & \
	go run ./scripts/devwatch --port $(DEV_PORT) --dir $(DEV_DIR) --ui-url http://127.0.0.1:5173

$(TOOLS)/golangci-lint $(TOOLS)/govulncheck:
	go build -modfile=tools/go.mod -o $(TOOLS)/ \
		github.com/golangci/golangci-lint/v2/cmd/golangci-lint \
		golang.org/x/vuln/cmd/govulncheck

lint: lint-go lint-web

lint-go: $(TOOLS)/golangci-lint $(TOOLS)/govulncheck
	$(TOOLS)/golangci-lint run ./...
	$(TOOLS)/golangci-lint fmt --diff ./...
	$(TOOLS)/govulncheck ./...
ifeq ($(UNAME),Darwin)
	# The window build (make app): its files compile only with the tag.
	$(TOOLS)/golangci-lint run --build-tags $(APP_TAGS) ./cmd/fh/... ./internal/desktop/...
	$(TOOLS)/govulncheck -tags $(APP_TAGS) ./cmd/fh
endif

lint-web: web-deps
	cd web && npm run typecheck && npm run lint && npm run format:check
	# The app's colours and animations follow the mockup (ADR 0012).
	sh scripts/mockup-drift.sh

test: web-deps
	cd web && npm test
	sh scripts/one-at-a-time_test.sh
	sh scripts/side-by-side_test.sh
	sh scripts/wait-ci_test.sh
	sh scripts/mockup-drift_test.sh
	sh scripts/pr-base_test.sh
	# go test's default is 10 minutes per package. On macOS CI internal/app
	# takes 270 to 410 s and once ran past 600 s and failed (PR #713, #364). CI's
	# job limit leaves room for 12m: see timeout-minutes in ci.yml.
	go test -race -timeout 12m ./...
ifeq ($(UNAME),Darwin)
	# Nothing tests the window build, so at least prove that it compiles.
	$(APP_ENV) go build -tags $(APP_TAGS) -o /dev/null ./cmd/fh
endif

# The load test is built only without -race (see internal/app/load_test.go).
load:
	go test -count=1 -v -run TestTenStreamingSessions ./internal/app/

stress:
	@scripts/one-at-a-time.sh "make stress" $(MAKE) --no-print-directory stress-unlocked

# STRESS_PKGS names packages to stress whole (the nightly job: ./...).
# Without it, scripts/stresstests picks the tests this branch added or
# changed, one "package pattern" line per package.
stress-unlocked:
	@if [ -n "$(STRESS_PKGS)" ]; then \
		echo "stress:" $(STRESS_PKGS); \
		go test -race -count=$(STRESS_COUNT) -cpu $(STRESS_CPU) -timeout 3h $(STRESS_PKGS); \
	else \
		picked=$$(go run ./scripts/stresstests) || exit 1; \
		if [ -z "$$picked" ]; then echo "stress: no Go test added or changed against $${STRESS_BASE:-origin/main}"; exit 0; fi; \
		echo "$$picked" | while read -r pkg pattern; do \
			echo "stress: $$pkg $$pattern"; \
			go test -race -count=$(STRESS_COUNT) -cpu $(STRESS_CPU) -timeout 3h -run "$$pattern" "$$pkg" || exit 1; \
		done; \
	fi

e2e-bins: build
	go build -o bin/fakeagent ./internal/acp/fakeagent  # the Agent the e2e Sessions talk to
	go build -ldflags "-X main.version=0.3.0-beta.2" -o bin/fh-beta ./cmd/fh  # fh as a beta release, for the rail's beta tag (#389)
	cd web && npx playwright install $(PLAYWRIGHT_INSTALL_FLAGS) chromium

e2e: e2e-bins
	cd web && npm run e2e

e2e-visual: e2e-bins
	cd web && npm run e2e:visual

e2e-visual-update: e2e-bins
	cd web && npm run e2e:visual -- --update-snapshots

check:
	@scripts/one-at-a-time.sh "make check" $(MAKE) --no-print-directory check-unlocked

# check-prep builds what more than one part needs, before the parts start:
# two of them building the UI or the lint tools at once would write the same
# files.
check-prep: web-deps $(TOOLS)/golangci-lint $(TOOLS)/govulncheck e2e-bins

# PART_MAKE is $(MAKE) read once, here: a recipe line that names $(MAKE)
# itself runs under make -n too, which would start the e2e part for real.
PART_MAKE := $(MAKE) --no-print-directory

ifeq ($(CHECK_JOBS),1)
check-unlocked: lint test e2e $(if $(CI),load)
else
check-unlocked: check-prep
	@scripts/side-by-side.sh \
		"lint-go=$(PART_MAKE) lint-go" \
		"lint-web=$(PART_MAKE) lint-web" \
		"test=$(PART_MAKE) test" \
		"e2e=cd web && npm run e2e"
ifdef CI
	@$(PART_MAKE) load
endif
endif

pr-base:
	@sh scripts/pr-base.sh

smoke:
	go run ./scripts/smoke

# Calls the real classifier and spends tokens: not part of check (#572).
scope-replay:
	go run ./scripts/scopereplay

site:
	./scripts/build-site.sh
