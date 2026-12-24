// Package metrics declares the mock provider's one metric on its own registry, served on /metrics.
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/isomnath/durin/mockprovider/contracts"
)

// PayoutsTotal is the metric name. result is its only label.
const (
	PayoutsTotal = "durin_mockprovider_payouts_total"
	LabelResult  = "result"
)

// Metrics owns the registry and the payout counter.
type Metrics struct {
	registry *prometheus.Registry
	payouts  *prometheus.CounterVec
}

// NewMetrics builds the registry with every result value at 0, so a baseline read before the first
// payout already sees all six series.
func NewMetrics() *Metrics {
	registry := prometheus.NewRegistry()
	payouts := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: PayoutsTotal,
		Help: "POST /payouts calls by result.",
	}, []string{LabelResult})
	registry.MustRegister(payouts)
	for _, result := range contracts.PayoutResults {
		payouts.WithLabelValues(result)
	}
	return &Metrics{registry: registry, payouts: payouts}
}

// RecordPayout counts one POST /payouts call with its result.
func (m *Metrics) RecordPayout(result string) {
	m.payouts.WithLabelValues(result).Inc()
}

// Handler serves the registry in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}
