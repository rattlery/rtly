.PHONY: gate hooks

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

hooks:
ifndef TERMS
	$(error TERMS is required: make hooks TERMS=<path to the private terms file>)
endif
	cp tools/hooks/pre-commit tools/hooks/commit-msg tools/hooks/pre-push "$$(git rev-parse --git-path hooks)"/
	git config rattlery.privateterms "$(TERMS)"
