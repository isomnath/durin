# mk/test.mk: the system-level suites (owner: tester). GNU Make 3.81 compatible.

.PHONY: test-safety test-durability

# The safety suite, checks safety-0 to safety-9. It changes the cluster: it starts refund
# workflows and runs rogue-agent-pod and rogue-agent-down. OFFLINE=1 uses the local module cache
# for the pinned yq. The suite plays scripted agents, so it runs with the model router in mode
# fake: scripts/with-model-mode.sh switches the mode when the cluster runs another one and puts
# it back afterwards.
test-safety:
	@echo "Running the safety suite (context kind-durin)"
	@OFFLINE="$(OFFLINE)" bash scripts/with-model-mode.sh fake bash scripts/test-safety.sh

# The durability suite, checks durability-1 to durability-5. It changes the cluster: it starts
# refund workflows and runs agent-kill. It runs with the model router in mode fake, switched and
# put back as for test-safety.
test-durability:
	@echo "Running the durability suite (context kind-durin)"
	@bash scripts/with-model-mode.sh fake bash scripts/test-durability.sh
