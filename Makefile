.PHONY: gate

GOLANGCI = golangci-lint
CONFIG = .config
YAMLLINT = yamllint@1.38.0

gate:
	$(GOLANGCI) run --config $(CONFIG)/golangci.yml
	$(GOLANGCI) fmt --config $(CONFIG)/golangci.yml --diff
	go test -race ./...
	go mod tidy -diff
	go tool govulncheck ./...
	markdownlint-cli2 --config $(CONFIG)/markdownlint.jsonc "**/*.md"
	typos --config $(CONFIG)/typos.toml
	uvx $(YAMLLINT) -s -c $(CONFIG)/yamllint.yml .
