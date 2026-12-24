# Go targets (owner: infra). GNU Make 3.81 compatible.
# A missing cmd/agent, cmd/execd or mockprovider/ folder is skipped with a message.

.PHONY: setup clean imports fmt vet lint compile build copy-config test test-cover test-cover-report test-cover-html

GO_MODULE=github.com/isomnath/durin
GO_OUT_DIR=out
GO_COVER_PROFILE=coverage.out
DURIN_EXECUTABLE=./$(GO_OUT_DIR)/durin
GO_PKGS=$(shell go list ./... 2>/dev/null)
GO_PKG_DIRS=$(shell go list -f '{{.Dir}}' ./... 2>/dev/null)
GO_BIN_DIR=$(shell go env GOPATH)/bin
GO_SECRET_PATTERN='sk-ant-[A-Za-z0-9_-]{20,}|-----BEGIN [A-Z ]*PRIVATE KEY-----'

# $(call GO_MOCKPROVIDER,<target>): run <target> in the mockprovider/ module, or print a skip line.
GO_MOCKPROVIDER=if [ -d mockprovider ]; then $(MAKE) -C mockprovider $(1); else echo "$(1): skipping mockprovider/ (directory missing)"; fi

setup:
	@echo "setting up build environment..."
	@echo "installing import manager tool ..."
	@go install golang.org/x/tools/cmd/goimports@latest
	@echo "installing lint tool (staticcheck) ..."
	@go install honnef.co/go/tools/cmd/staticcheck@latest
	@echo "downloading project dependencies ..."
	@go mod download
	@$(call GO_MOCKPROVIDER,setup)

clean:
	@echo "cleaning build output and test cache..."
	@rm -rf $(GO_OUT_DIR)/ || true
	@rm -f *.out || true
	@go clean -testcache || true
	@$(call GO_MOCKPROVIDER,clean)

imports:
	@echo "running imports..."
	@$(GO_BIN_DIR)/goimports -w -local $(GO_MODULE) $(GO_PKG_DIRS)
	@$(call GO_MOCKPROVIDER,imports)

fmt:
	@echo "running fmt..."
	@go fmt ./...
	@$(call GO_MOCKPROVIDER,fmt)

vet:
	@echo "running vet..."
	@go vet ./...
	@$(call GO_MOCKPROVIDER,vet)

lint:
	@echo "running lint (staticcheck)..."
	@$(GO_BIN_DIR)/staticcheck $(GO_PKGS)
	@$(call GO_MOCKPROVIDER,lint)

compile:
	@echo "building executables into $(GO_OUT_DIR)/..."
	@mkdir -p $(GO_OUT_DIR)/
	@echo "building durin..."
	@go build -o $(DURIN_EXECUTABLE) ./cmd/durin
	@if [ -d cmd/agent ]; then echo "building agent..."; go build -o ./$(GO_OUT_DIR)/agent ./cmd/agent; \
	else echo "compile: skipping cmd/agent (directory missing)"; fi
	@if [ -d cmd/execd ]; then echo "building execd..."; go build -o ./$(GO_OUT_DIR)/execd ./cmd/execd; \
	else echo "compile: skipping cmd/execd (directory missing)"; fi
	@$(call GO_MOCKPROVIDER,compile)

build: imports lint vet compile

copy-config:
	@echo "copying sample config and secrets to the git-ignored real files..."
	@FORCE=$(FORCE) bash scripts/copy-config.sh

test: clean
	@echo "running tests..."
	@go test $(GO_PKGS)
	@$(call GO_MOCKPROVIDER,test)
	@echo "scanning for secrets in git..."
	@if git ls-files | grep -E '(^|/)(config|secrets)\.yaml$$'; then \
		echo "secrets scan: FAIL, a real config.yaml or secrets.yaml is tracked"; exit 1; fi
	@if git grep -qIE --untracked $(GO_SECRET_PATTERN); then \
		echo "secrets scan: FAIL, secret-shaped value in (file names only):"; \
		git grep -lIE --untracked $(GO_SECRET_PATTERN); exit 1; fi
	@echo "secrets scan: PASS"

test-cover: clean
	@echo "running tests with coverage..."
	@mkdir -p $(GO_OUT_DIR)/
	@go test $(GO_PKGS) -coverprofile=$(GO_COVER_PROFILE)
	@$(call GO_MOCKPROVIDER,test-cover)

test-cover-report: test-cover
	@echo 'Total coverage: '`go tool cover -func $(GO_COVER_PROFILE) | tail -1 | awk '{print $$3}'`

test-cover-html: test-cover
	@echo "writing HTML coverage report..."
	@go tool cover -html=$(GO_COVER_PROFILE) -o $(GO_OUT_DIR)/coverage.html
	@echo "coverage report: $(GO_OUT_DIR)/coverage.html"

