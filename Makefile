export GOMAXPROCS = 4
export GOFLAGS += -p=2

ACTIONLINT = github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
ZIZMOR = zizmor@1.33.1

WINRES = github.com/tc-hib/go-winres@v0.3.3

.PHONY: gate tags text markdown typos yaml actionlint zizmor fmt tidy lint audit vuln licences test resource

GOLICENSES = github.com/google/go-licenses/v2@v2.0.1
GOLANGCI = golangci-lint
CONFIG = .config
YAMLLINT = yamllint@1.38.0

resource:
	go run $(WINRES) make --in .config/winres/winres.json --out cmd/rtly/rsrc --arch amd64,arm64 --file-version $(VERSION) --product-version $(VERSION)

test:
	go test -race -count=1 -timeout 90m ./...

gate:
	$(MAKE) tags
	$(MAKE) -j4 --output-sync=target text
	$(MAKE) actionlint fmt tidy lint audit

tags:
	go run ./cmd/tagcheck

text: markdown typos yaml zizmor

markdown:
	markdownlint-cli2 --config $(CONFIG)/markdownlint.jsonc "**/*.md"

typos:
	typos --config $(CONFIG)/typos.toml

yaml:
	uvx $(YAMLLINT) -s -c $(CONFIG)/yamllint.yml .

actionlint:
	go run $(ACTIONLINT) -shellcheck= .github/workflows/*.yml

zizmor:
	uvx $(ZIZMOR) --pedantic .github/workflows

fmt:
	$(GOLANGCI) fmt --config $(CONFIG)/golangci.yml --diff

tidy:
	go mod tidy -diff

lint:
	$(GOLANGCI) run --allow-parallel-runners --config $(CONFIG)/golangci.yml

audit: vuln licences

vuln:
	go tool govulncheck ./...

licences:
	GOFLAGS="$(subst -trimpath,,$(GOFLAGS))" go run $(GOLICENSES) check ./... --allowed_licenses=Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0
