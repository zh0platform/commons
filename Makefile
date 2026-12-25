# The Go release the checks run with; go.mod's go line stays the lowest version the module needs.
GO_TOOLCHAIN := 1.27.5
LINT := bin/golangci-lint
GO_TEST := go test -count=1 -race -shuffle=on
# The build tags that together compile every test.
TAGS := database,stack,keycloak,ghcr,diskfault
# The module's own runner, with its test product (internal/selftest) and netfault's Toxiproxy: every run of all
# packages needs both.
RUNNER := go run ./internal/selftest/withdb --compose netfault/testdata/compose.yaml
COUNT ?= 20
BASE ?= origin/main
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0
# The release binaries scripts/install-release.sh installs, pinned per platform: the canonical platform from uname, the
# asset name for it and the asset's SHA-256. A bump changes a version and its values together, 7 days after the release.
PLATFORM := $(shell uname -s | tr '[:upper:]' '[:lower:]')-$(shell uname -m | sed -e 's/^x86_64$$/amd64/' -e 's/^aarch64$$/arm64/')
INSTALL_RELEASE := sh scripts/install-release.sh
BINDIR ?= $(CURDIR)/bin
BETTERLEAKS_VERSION := 1.10.1
BETTERLEAKS_ASSET_darwin-amd64 := darwin_x64
BETTERLEAKS_ASSET_darwin-arm64 := darwin_arm64
BETTERLEAKS_ASSET_linux-amd64 := linux_x64
BETTERLEAKS_ASSET_linux-arm64 := linux_arm64
BETTERLEAKS_SHA256_darwin-amd64 := 1ae2e3885d161918d8ad2e911e205e73f0d9ffba52c85b38126586c52d355ef4
BETTERLEAKS_SHA256_darwin-arm64 := ca91eb3b006f15478411f235b5e2712fb15cea74f6701ebadc2364efe0af1403
BETTERLEAKS_SHA256_linux-amd64 := c174b42d7aa60caf58c0c3e555c0e4bed01fe6b0d99a412bce777b5af4ce913e
BETTERLEAKS_SHA256_linux-arm64 := 62a63199f9f61a6b5e5a6f58f048493db20fbc8c770014f4d903a4d97886e1bf
# ORAS, which make ghcr runs sbom-retention with: its release carries no signature bundle, so only the digests.
ORAS_VERSION := 1.4.0
ORAS_SHA256_darwin-amd64 := 17d5c1b435023fe86c3a36bfbf048ac352c61484350c5250ce31131f104a2802
ORAS_SHA256_darwin-arm64 := 0a7f499bb28793a97bd0939de8654607e753ff6082fd72697a700868b9cdab53
ORAS_SHA256_linux-amd64 := d8e1dce2fd8ce996f1d901845b688eb0cf505a6082897606f053825bb47935d1
ORAS_SHA256_linux-arm64 := 0791fc200831563e498638d30e8ee8aac20ad1da2610760120fe3f770e12a8a4

export GOTOOLCHAIN := local
export GOFLAGS := -mod=readonly

.NOTPARALLEL:
.PHONY: qa fix unit stack keycloak ghcr disk-fault tests flake mutate lint check-tools fmt-check vet tidy-check names sleeps vuln \
	hooks install-betterleaks install-oras betterleaks-version allowlists allowlists-proof shared-list ci-form test-map secrets-staged secrets-history

qa: check-tools fmt-check vet lint tidy-check names sleeps vuln allowlists allowlists-proof shared-list ci-form test-map tests stack

fix: check-tools
	$(LINT) fmt
	$(LINT) run --fix
	go fix -tags $(TAGS) ./...
	go mod tidy

# Unit tests and the database tests of testdb, against the test product's own server.
unit:
	$(RUNNER) -- $(GO_TEST) -tags database ./...

# The runner as a real process, and the load generator's image built and run (./capacity). The runner starts runs of
# its own, each up to 12 minutes on a cold machine (withdb/stack_test.go, runBound), so the tests get 20, inside the CI
# job's 30.
stack:
	$(GO_TEST) -timeout 20m -tags stack ./withdb ./capacity

# The module's Keycloak, started once.
keycloak:
	$(RUNNER) --keycloak -- $(GO_TEST) -tags keycloak ./keycloak

# sbom-retention against GHCR (G-11), on the test package only .github/workflows/retention.yml writes. GH_TOKEN writes
# and deletes its versions, GITHUB_ACTOR is the token's user; the login goes to the Docker config DOCKER_CONFIG names.
ghcr: install-oras
	@printf '%s' "$${GH_TOKEN:?GH_TOKEN must hold a token that writes the test package}" | \
		"$(BINDIR)/oras" login ghcr.io -u "$${GITHUB_ACTOR:?GITHUB_ACTOR must name the token's user}" --password-stdin
	go test -v -count=1 -timeout 5m -tags ghcr -run '^TestRetentionOnGHCR' ./cmd/sbom-retention

# disk-fault on real loop volumes (G-16). It mounts, unmounts and fills the machine's disk as root: only on one that is
# thrown away, as CI's disk-fault job is.
disk-fault:
	go test -c -tags diskfault -o bin/disk-fault.test ./cmd/disk-fault
	sudo bin/disk-fault.test -test.v -test.shuffle=on -test.timeout 5m

# unit and keycloak on one stack, as make qa runs them.
tests:
	$(RUNNER) --keycloak -- $(GO_TEST) -tags database,keycloak ./...

flake:
	@if [ -z "$(TESTS)" ]; then echo "usage: make flake TESTS='<regexp>' [COUNT=20]"; exit 2; fi
	$(RUNNER) -- $(GO_TEST) -count=$(COUNT) -tags database -run '$(TESTS)' ./...

# Mutation testing on the lines changed since BASE (.gomutants.yml).
mutate:
	@test -z "$$(git status --porcelain)" || { echo "make mutate needs a clean tree: commit first"; exit 1; }
	$(RUNNER) -- go run github.com/gomutants/gomutants@v0.7.5 --workers 2 --changed-since $(BASE) --tags database \
		--cache=bin/gomutants-cache.json --output bin/mutation-report.json ./...

lint: check-tools
	$(LINT) run

check-tools:
	@./scripts/check-tools.sh $(GO_TOOLCHAIN)

fmt-check: check-tools
	$(LINT) fmt --diff

vet:
	go vet -tags $(TAGS) ./...

tidy-check:
	go mod tidy -diff

# The module is shared by several products: no Go, YAML, shell, TOML or template file of it names one.
NAMED := '*.go' '*.yaml' '*.yml' '*.sh' '*.toml' '*.tmpl' '*.tsv' '*.list'
names:
	@! git grep --untracked -il -e bff -e membership -e agent -- $(NAMED) || { echo "names: the files above name a product; describe it in a testdb.Product instead"; exit 1; }

vuln:
	go run $(GOVULNCHECK) -tags $(TAGS) ./...

# No script, workflow or hook sleeps (Go's sleeps: forbidigo in .golangci.yml). Each pause it lists, by file and line,
# with its reason:
# - the Dependabot group merge's poll of a pull request's mergeability, which GitHub computes in a background job and
#   shows only to a caller that asks again (REST "Get a pull request"; cli/cli#8092).
SCRIPTS := '*.sh' '*.yml' '*.yaml' '*Dockerfile*' Makefile '.githooks/*'
LISTED_SLEEPS := ^\.github/workflows/dependabot-group-merge\.yml:[0-9]+:[[:space:]]+sleep[[:space:]]2$$
sleeps:
	@found=$$(git grep --untracked -nE '(^|[^[:alnum:]_./$$-])sleep([[:space:]]+([0-9.$$"{]|inf)|"[[:space:]]*,[[:space:]]*"?([0-9.$$]|inf))' -- $(SCRIPTS) | grep -vE '$(LISTED_SLEEPS)'); \
		[ -z "$$found" ] || { printf '%s\n' "$$found"; echo "sleeps: wait for a condition, bounded by a timeout; a poll or backoff pause stands only where the Makefile lists it with its reason"; exit 1; }

hooks:
	git config core.hooksPath .githooks

# Each install target stops naming the platform when no build is pinned for it.
PINNED = test -n "$(1)" || { echo "$(2): no pinned build for $(PLATFORM)"; exit 1; }
# A pinned tool's version command must print the expected line; otherwise the check names the install target.
REQUIRE_VERSION = out=$$("$(BINDIR)/$(1)" $(2) 2>&1) && printf '%s\n' "$$out" | grep -qxE '$(subst .,\.,$(3))' || { echo "$(1) $(4) is required at $(BINDIR)/$(1): run make install-$(1)"; exit 1; }

install-betterleaks:
	@$(call PINNED,$(BETTERLEAKS_SHA256_$(PLATFORM)),betterleaks)
	@$(INSTALL_RELEASE) betterleaks "$(BINDIR)" \
		https://github.com/betterleaks/betterleaks/releases/download/v$(BETTERLEAKS_VERSION)/betterleaks_$(BETTERLEAKS_VERSION)_$(BETTERLEAKS_ASSET_$(PLATFORM)).tar.gz \
		"$(BETTERLEAKS_SHA256_$(PLATFORM))" betterleaks

install-oras:
	@$(call PINNED,$(ORAS_SHA256_$(PLATFORM)),oras)
	@$(INSTALL_RELEASE) oras "$(BINDIR)" \
		https://github.com/oras-project/oras/releases/download/v$(ORAS_VERSION)/oras_$(ORAS_VERSION)_$(subst -,_,$(PLATFORM)).tar.gz \
		"$(ORAS_SHA256_$(PLATFORM))" oras

# The pinned binary the secret scripts run, and its version check.
export BETTERLEAKS = $(BINDIR)/betterleaks
betterleaks-version:
	@$(call REQUIRE_VERSION,betterleaks,version,$(BETTERLEAKS_VERSION),$(BETTERLEAKS_VERSION))

# The allow lists (README, "Allow lists"): canonical, none expired, no other ignore file, and the probe fires.
allowlists: betterleaks-version
	@sh scripts/check-allowlists.sh

# Proves the allow-list check catches what no tool catches by itself: each fixture in test/allowlists must fail with the
# cause its first line names ("# expect: <cause>"), and each list in test/accepted (commons only, not shared) must pass.
allowlists-proof:
	@for list in test/accepted/*; do sh scripts/check-allowlists.sh "$$list" \
		|| { echo "the allow-list check refused $$list, whose forms it must accept"; exit 1; }; done
	@for fixture in test/allowlists/*; do \
		cause=$$(sed -n '1s/^# expect: //p' "$$fixture"); \
		out=$$(sh scripts/check-allowlists.sh "$$fixture" 2>&1) && status=0 || status=$$?; \
		if [ -z "$$cause" ] || [ $$status -ne 1 ] || ! printf '%s\n' "$$out" | grep -qF "$$cause"; then \
			printf '%s\n' "$$out"; echo "the allow-list check did not flag $$fixture with its expected cause"; exit 1; fi; \
	done

# The canonical files products copy (README, "Shared scanning form"): scripts/shared.list names exactly this set,
# sorted bytewise, one plain path a line.
SHARED := scripts/check-allowlists.sh scripts/findings.tmpl scripts/install-release.sh scripts/scan-image.sh \
	scripts/scan-secrets.sh scripts/shared.list
shared-list:
	@{ printf '%s\n' $(SHARED); git ls-files test/allowlists; } | LC_ALL=C sort | diff - scripts/shared.list \
		|| { echo "shared-list: scripts/shared.list must name exactly the canonical files, sorted"; exit 1; }
	@! LC_ALL=C grep -vE '^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$$' scripts/shared.list \
		|| { echo "shared-list: rename the paths above to letters, digits and ._- only, no segment starting with a dot"; exit 1; }

# The scripts of the scope action and the Dependabot group merge as GitHub runs them (bash -e), against a stubbed gh.
ci-form:
	bash scripts/check-ci-form.sh

# TESTS.md against the module's tests (docs/test-map.md).
test-map:
	go run ./cmd/test-map

# Scans what is staged for the commit being made (the pre-commit hook).
secrets-staged: allowlists
	@sh scripts/scan-secrets.sh staged

# The last commit before the secret scans began. Its history was scanned in full before publishing and holds three
# findings, each a test value (the triage, finding by finding, is in the closure record of the story that set it,
# 2026-11-24). It never moves forward; only a full re-triage of the history before a new value may change it.
SCAN_SINCE := f41edaec1cd2751dccb33213c037399630fae6f5

# Scans every commit since SCAN_SINCE that HEAD reaches, as the Secrets workflow does.
secrets-history: allowlists
	@sh scripts/scan-secrets.sh history $(SCAN_SINCE)
