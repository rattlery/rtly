export GOMAXPROCS = 4
export GOFLAGS += -p=2

ACTIONLINT = github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
ZIZMOR = zizmor@1.33.1

WINRES = github.com/tc-hib/go-winres@v0.3.3

.PHONY: gate test resource

GOLICENSES = github.com/google/go-licenses/v2@v2.0.1
GOLANGCI = golangci-lint
CONFIG = .config
YAMLLINT = yamllint@1.38.0

resource:
	go run $(WINRES) make --in .config/winres/winres.json --out cmd/rtly/rsrc --arch amd64 --file-version $(VERSION) --product-version $(VERSION)

test:
	go test -race -count=1 -timeout 90m ./...

gate:
	$(GOLANGCI) run --allow-parallel-runners --config $(CONFIG)/golangci.yml
	$(GOLANGCI) fmt --config $(CONFIG)/golangci.yml --diff
	go mod tidy -diff
	go tool govulncheck ./...
	GOFLAGS="$(subst -trimpath,,$(GOFLAGS))" go run $(GOLICENSES) check ./... --allowed_licenses=Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0
	markdownlint-cli2 --config $(CONFIG)/markdownlint.jsonc "**/*.md"
	typos --config $(CONFIG)/typos.toml
	uvx $(YAMLLINT) -s -c $(CONFIG)/yamllint.yml .
	go run $(ACTIONLINT) -shellcheck= .github/workflows/*.yml
	uvx $(ZIZMOR) --pedantic .github/workflows
