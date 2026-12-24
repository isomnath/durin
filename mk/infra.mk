# Cluster targets (owner: infra). GNU Make 3.81 compatible.
# Every kubectl and istioctl call passes --context kind-durin, never the current context.

.PHONY: setup-local-directories clean-stale-infra setup-local-infra deploy up down images check-infra demo model-mode

DURIN_LOCAL_DIR=.local

setup-local-directories:
	@echo "recreating local volume folder $(DURIN_LOCAL_DIR)/..."
	@rm -rf $(DURIN_LOCAL_DIR) || true
	@mkdir -p $(DURIN_LOCAL_DIR)/receipts
	@chmod 0777 $(DURIN_LOCAL_DIR)/receipts

clean-stale-infra:
	@echo "cleaning stale infra (kind cluster durin and its containers)..."
	@bash scripts/clean-stale-infra.sh || true

setup-local-infra: clean-stale-infra setup-local-directories
	@echo "setting up local infra..."
	@bash scripts/setup-local-infra.sh
	@echo "building and loading images into the new cluster..."
	@$(MAKE) images

# deploy depends on nothing, so it never races setup-local-infra under make -j. It generates the
# durin ConfigMap and Secret from the git-ignored config.yaml and secrets.yaml.
deploy:
	@echo "deploying the durin workload..."
	@bash scripts/deploy.sh

# Sequential sub-makes keep the order (cluster and images, then deploy) even under make -j.
up:
	@echo "bringing up local infra, then deploying durin..."
	@$(MAKE) setup-local-infra
	@$(MAKE) deploy

down: clean-stale-infra

# Builds every image that has a Dockerfile for the host arch and loads it into kind. An expected
# image without a Dockerfile gets a skip line.
images:
	@echo "building images..."
	@bash images/build.sh

# Proves the cluster, mesh and network boundary with throwaway probes (deploy/k8s/probes/), one PASS or FAIL line each.
check-infra:
	@echo "checking infra on kind cluster durin..."
	@bash scripts/check-infra.sh

# Demo inputs. MODEL (default or fake) and KILL_KEY (1, default only) are untrusted
# command-line values, checked by scripts/demo.sh. They are pinned against Make expansion: a command-line
# variable is recursive, so Make would expand a value such as $(shell ...) when it exports it.
# $(value ...) keeps the raw text as a simple variable and export hands it to the recipe, which
# reads $$MODEL and $$KILL_KEY from the environment and never splices $(MODEL) or $(KILL_KEY)
# into its text. demo.sh turns them into the router mode and the deploy overrides.
ifneq ($(origin MODEL),undefined)
override MODEL := $(value MODEL)
export MODEL
endif
ifneq ($(origin KILL_KEY),undefined)
override KILL_KEY := $(value KILL_KEY)
export KILL_KEY
endif

# UI is untrusted too and is pinned the same way. After the demo prints its verdict, the recipe
# runs scripts/ui.sh (the make ui target), which port-forwards and opens the Temporal UI and Grafana,
# then waits for Ctrl-C.
# - UI unset or empty: the tabs open only when stdout is a terminal. A captured run, such as
#   a pipe or a redirect, never opens a tab and never blocks.
# - UI=1: the tabs always open. UI=0: they never open. Any other value is refused before the demo.
# The tabs open after the demo and not before it, because the demo may redeploy durin, which
# would break a port-forward that was already up. The demo's exit code is kept: the UI step
# never changes it.
ifneq ($(origin UI),undefined)
override UI := $(value UI)
export UI
endif

# MODE and FORCE are the inputs of make model-mode, untrusted and pinned the same way.
# scripts/model-mode.sh reads $$MODE and $$FORCE from the environment and checks them.
ifneq ($(origin MODE),undefined)
override MODE := $(value MODE)
export MODE
endif
ifneq ($(origin FORCE),undefined)
override FORCE := $(value FORCE)
export FORCE
endif

## model-mode [MODE=default|fake] [FORCE=1]: switch the model router of the running durin between the configured primary and secondary providers (default) and the scripted model (fake). No MODE prints the deployed mode
model-mode:
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/model-mode.sh"

demo:
	@if [ ! -f scripts/demo.sh ]; then echo "demo: scripts/demo.sh is missing"; exit 1; fi
	@case "$$UI" in ""|0|1) ;; *) echo "demo: FAIL, UI must be empty, 0 or 1. Nothing was changed."; exit 2 ;; esac
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/demo.sh"; rc=$$?; \
	if [ "$$UI" = "1" ] || { [ -z "$$UI" ] && [ -t 1 ]; }; then \
		echo "demo: opening the visualization tools (UI=0 to skip)"; \
		bash "$(CURDIR)/scripts/ui.sh" || true; \
	fi; \
	exit $$rc
