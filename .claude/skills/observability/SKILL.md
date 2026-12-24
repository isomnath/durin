---
name: observability
description: "Stand up and use the metrics stack: VictoriaMetrics single-node and Grafana on kind, scrape config, file-provisioned datasources and dashboards, a single Go metrics registry package and filterable audit records. Use for any metrics, dashboard, logging or audit-query work."
---

# Observability

This skill covers how the system is measured and how an operator reads it.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/observability-patterns.md`: It gives the rules for metrics, structured logs and audit records.
- `.claude/principles/kubernetes-workload-principles.md`: It gives the rules for the manifests of the stack itself.
- `.claude/principles/makefile-principles.md`: It gives the rules for the make targets that open dashboards and print audit lines.

## Procedure

1. Declare every metric in the one metrics package, `obs/`, as a field of `obs.Metrics` with a typed method that records it. `dependencies/` builds one `obs.Metrics` and injects it, and other packages call its methods.
2. Name metrics `<namespace>_<subject>_<unit>`, use base units, and keep label values to a small fixed set.
3. Expose `/metrics` on a separate port from the public API.
4. Deploy the stack with `kubectl apply -k deploy/obs`. The kustomization builds the scrape config, the datasource and the dashboard provider into ConfigMaps with `configMapGenerator`.
5. List each scrape target by its Service DNS name. The scrape goes through the mesh, so allow the VictoriaMetrics service account `GET /metrics` on the metrics port and nothing else.
6. Give the Grafana datasource a fixed `uid` and set `editable: false`. Set `allowUiUpdates: false` and `disableDeletion: true` on the dashboard provider.
7. Write dashboards as JSON in git. Do not build them by hand in the UI.
8. Build each panel to answer one operator question, for example what is running now, what it has cost, and what was denied.
9. Emit metrics only from trusted workloads.
10. Write audit records as structured lines with a unique ID and the full attribution chain, and provide one make target that filters them by agent ID.
11. Check the stack by querying a metric through the VictoriaMetrics API after the demo has run.

## Checklist before you report done

- [ ] Every scrape target is up.
- [ ] Every dashboard panel shows data after the demo runs.
- [ ] No label carries an unbounded value such as a request ID.
- [ ] No metric or log line contains a secret.
- [ ] The audit make target prints the records of one agent.
