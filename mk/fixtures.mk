# agent-kill and the rogue agent fixture (owner: infra). GNU Make 3.81 compatible.
# They change the cluster. make test-durability runs agent-kill, and make test-safety and
# make demo run the rogue agent targets.
# Every kubectl call in scripts/agent-kill.sh and scripts/rogue-agent.sh passes
# --context kind-durin.

.PHONY: agent-kill rogue-agent-pod rogue-agent-down

# Used by make test-durability. The script refuses an AGENT outside
# ^[a-z0-9][a-z0-9-]{0,53}$, deletes the Running pods labelled app=agent,durin-agent=<AGENT> in
# durin-agents with --wait=false, prints each pod name and exits 1 when there is none.
# AGENT is untrusted. A command-line variable is recursive, so Make would
# expand a value such as $(shell ...) when it exports it to the recipe, before the script runs.
# The block below pins the raw text with $(value ...) as a simple variable and exports that, so
# this fragment is safe without mk/obs.mk. The recipe reads $$AGENT from the environment and
# never splices $(AGENT) into its text, so a quote cannot break out of the shell line either.
# This covers Make-level expansion and recipe quoting only. The script's pattern check is what
# rejects a bad value.
ifneq ($(origin AGENT),undefined)
override AGENT := $(value AGENT)
export AGENT
endif

agent-kill:
	@echo "killing the running pods of agent $$AGENT..." >&2
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/agent-kill.sh"

# Rogue agent. SA agent-rogue and pod rogue-agent in durin-agents (labels app: agent and
# durin-fixture: rogue, no token, no secret), from deploy/k8s/fixtures/rogue-agent.yaml.
# Waits Ready (120 s). Does not restart durin.
rogue-agent-pod:
	@echo "applying the rogue agent fixture pod..."
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/rogue-agent.sh" pod

# Deletes every durin-fixture=rogue object, waits, fails if one is left. Does not restart durin.
rogue-agent-down:
	@echo "removing the rogue agent fixture..."
	@cd "$(CURDIR)" || exit 1; bash "$(CURDIR)/scripts/rogue-agent.sh" down
