# mockprovider module Go targets. They carry the root's Go target names, and the root calls them as
# `make -C mockprovider <target>`. GNU Make 3.81 compatible.

.PHONY: setup clean imports fmt vet lint compile build copy-config test test-cover test-cover-report test-cover-html start-application

GO_MODULE=github.com/isomnath/durin/mockprovider
GO_OUT_DIR=out
GO_COVER_PROFILE=coverage.out
MOCKPROVIDER_EXECUTABLE=./$(GO_OUT_DIR)/mockprovider
GO_PKGS=$(shell go list ./... 2>/dev/null)
GO_PKG_DIRS=$(shell go list -f '{{.Dir}}' ./... 2>/dev/null)
GO_BIN_DIR=$(shell go env GOPATH)/bin

setup:
	@echo "mockprovider: downloading module dependencies ..."
	@go mod download

clean:
	@echo "mockprovider: cleaning build output and test cache..."
	@rm -rf $(GO_OUT_DIR)/ || true
	@rm -f *.out || true
	@go clean -testcache || true

imports:
	@echo "mockprovider: running imports..."
	@$(GO_BIN_DIR)/goimports -w -local $(GO_MODULE) $(GO_PKG_DIRS)

fmt:
	@echo "mockprovider: running fmt..."
	@go fmt ./...

vet:
	@echo "mockprovider: running vet..."
	@go vet ./...

lint:
	@echo "mockprovider: running lint (staticcheck)..."
	@$(GO_BIN_DIR)/staticcheck $(GO_PKGS)

compile:
	@echo "mockprovider: building $(MOCKPROVIDER_EXECUTABLE)..."
	@mkdir -p $(GO_OUT_DIR)/
	@go build -o $(MOCKPROVIDER_EXECUTABLE) .

build: imports lint vet compile

copy-config:
	@echo "mockprovider: copying config.sample.yaml to the git-ignored config.yaml..."
	@if [ -f config.yaml ] && [ "$(FORCE)" != "1" ]; then echo "mockprovider: config.yaml exists, keeping it (FORCE=1 overwrites)"; \
	else cp config.sample.yaml config.yaml; fi

test: clean
	@echo "mockprovider: running tests..."
	@go test $(GO_PKGS)

test-cover: clean
	@echo "mockprovider: running tests with coverage..."
	@mkdir -p $(GO_OUT_DIR)/
	@go test $(GO_PKGS) -coverprofile=$(GO_COVER_PROFILE)

test-cover-report: test-cover
	@echo 'mockprovider: total coverage: '`go tool cover -func $(GO_COVER_PROFILE) | tail -1 | awk '{print $$3}'`

test-cover-html: test-cover
	@echo "mockprovider: writing HTML coverage report..."
	@go tool cover -html=$(GO_COVER_PROFILE) -o $(GO_OUT_DIR)/coverage.html
	@echo "mockprovider: coverage report: $(GO_OUT_DIR)/coverage.html"

start-application:
	@echo "mockprovider: starting (MOCKPROVIDER_API_KEY must be set in the environment)..."
	@$(MOCKPROVIDER_EXECUTABLE)
