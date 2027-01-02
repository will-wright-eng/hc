REPO_ROOT := $(shell git rev-parse --show-toplevel)
HOTSPOTS_JSON ?= hotspots.json
CHANGED_TXT ?= changed.txt
ANCHORS_TXT ?= anchors.txt

GOLANGCI_VERSION = v2.16.0

VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS  = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

.PHONY: $(shell sed -n -e '/^$$/ { n ; /^[^ .\#][^ ]*:/ { s/:.*$$// ; p ; } ; }' $(MAKEFILE_LIST))

.DEFAULT_GOAL := help

help: ## list make commands
	@echo ${MAKEFILE_LIST}
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## build the hc binary
	go build -ldflags "$(LDFLAGS)" -o hc $(REPO_ROOT)/cmd/hc

test: ## run tests
	go test $(REPO_ROOT)/...

clean: ## clean the build artifacts
	rm -f hc

install: ## install the hc binary
	go install $(REPO_ROOT)/cmd/hc

lint: ## run linting (rules in .golangci.yaml)
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run

e2e: ## run e2e tests with decay, indentation, and report
	./hc analyze --json | ./hc md report

# anchors.txt has a row for every changed.txt path: the first hunk line when
# the diff has one, else 1 (binary and mode-only changes have no hunk). hc
# annotate reads the anchor keys as "files this PR touches" for co-change
# partner notices, so the list must be complete, not just anchored.
pr-changed-files: ## write changed.txt + anchors.txt for BASE_SHA...HEAD_SHA
	@test -n "$${BASE_SHA:-}" || (echo "BASE_SHA is required" >&2; exit 1)
	@test -n "$${HEAD_SHA:-}" || (echo "HEAD_SHA is required" >&2; exit 1)
	git diff --name-only --diff-filter=ACM "$${BASE_SHA}...$${HEAD_SHA}" -- > "$(CHANGED_TXT)"
	git diff --unified=0 --diff-filter=ACM "$${BASE_SHA}...$${HEAD_SHA}" -- | \
		awk 'FILENAME==ARGV[1]{order[++n]=$$0; next} /^\+\+\+ b\//{f=substr($$0,7); sub(/[ \t]+$$/,"",f); next} /^@@ /{if(f!="" && !(f in line)){s=$$3; sub(/^\+/,"",s); sub(/,.*/,"",s); line[f]=s}} END{for(i=1;i<=n;i++){p=order[i]; print p "\t" ((p in line)?line[p]:1)}}' "$(CHANGED_TXT)" - \
		> "$(ANCHORS_TXT)"

pr-hotspots-json: ## write hotspots.json by analyzing ../hc-base restricted to changed.txt
	$(REPO_ROOT)/hc analyze --json --files-from "$(CHANGED_TXT)" ../hc-base > "$(HOTSPOTS_JSON)"

pr-hotspots-json-no-min-age: ## like pr-hotspots-json but disables the 14-day file age floor (for manual reruns)
	$(REPO_ROOT)/hc analyze --json --no-min-age --files-from "$(CHANGED_TXT)" ../hc-base > "$(HOTSPOTS_JSON)"

pr-annotations: ## emit GitHub Actions annotations for changed hotspot files
	$(REPO_ROOT)/hc annotate --input "$(HOTSPOTS_JSON)" --anchor-lines "$(ANCHORS_TXT)"

eval-ignore: ## eval `hc md ignore | claude -p` coverage (TRIALS=N, OUTDIR=path)
	uv run --script $(REPO_ROOT)/scripts/eval_ignore_prompt.py -n 5 -o /tmp/eval-ignore/
