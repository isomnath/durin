# Observability helpers. GNU Make 3.81 compatible.

.PHONY: audit status ui receipts

# Untrusted command-line values. A command-line variable is
# recursive, so Make would expand a value such as $(shell ...) when it exports it to a recipe.
# Pinning the raw text with $(value ...) as a simple variable and exporting that stops it. The
# scripts read the value from the environment and check its pattern before any call.
ifneq ($(origin ID),undefined)
override ID := $(value ID)
export ID
endif
ifneq ($(origin AGENT),undefined)
override AGENT := $(value AGENT)
export AGENT
endif
ifneq ($(origin NO_OPEN),undefined)
override NO_OPEN := $(value NO_OPEN)
export NO_OPEN
endif
ifneq ($(origin OPEN),undefined)
override OPEN := $(value OPEN)
export OPEN
endif

## audit [AGENT=<id>]: print the gateway audit lines from GET /audit on :9090 (read-only)
audit:
	@echo "Reading the audit ring from svc/durin :9090 /audit $$AGENT"
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/audit.sh"

## status ID=<refund_id>: print the GET /refunds/<id> envelope from svc/durin :8080 (read-only)
status:
	@echo "Reading refund $$ID from svc/durin :8080 /refunds" >&2
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/status.sh"

## ui [NO_OPEN=1]: port-forward and open the Temporal UI and Grafana (read-only)
ui:
	@echo "Opening the visualization tools of kind cluster durin (Ctrl-C to stop)"
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/ui.sh"

## receipts [OPEN=1]: list the refund receipt PDFs the comms agents rendered, in .local/receipts on the host (read-only)
receipts:
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/receipts.sh"
