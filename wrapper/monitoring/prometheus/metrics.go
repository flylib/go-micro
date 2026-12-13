package prometheus

import (
	"github.com/prometheus/client_golang/prometheus"
)

// metrics bundles the counters/histograms used by the wrappers.
type metrics struct {
	requestTotal    *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
}

// metricLabels are the labels we use on every metric. They intentionally
// stay on a small, low-cardinality set: high-cardinality labels (e.g. the
// full request body) must not end up in Prometheus.
var metricLabels = []string{"service", "endpoint", "status"}

// Let the registerer own collector identity and lifetime. Two services can
// use identical metric names with independent registries or const labels.
func getMetrics(opts Options) *metrics {
	counter := prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace:   opts.Namespace,
			Subsystem:   opts.Subsystem,
			Name:        opts.Name + "_request_total",
			Help:        "How many go-micro requests processed, partitioned by service, endpoint and status.",
			ConstLabels: opts.ConstLabels,
		},
		metricLabels,
	)

	histogram := prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace:   opts.Namespace,
			Subsystem:   opts.Subsystem,
			Name:        opts.Name + "_request_duration_seconds",
			Help:        "Histogram of go-micro request latencies in seconds, partitioned by service, endpoint and status.",
			ConstLabels: opts.ConstLabels,
			Buckets:     opts.Buckets,
		},
		metricLabels,
	)

	return &metrics{
		requestTotal:    register(opts.Registerer, counter).(*prometheus.CounterVec),
		requestDuration: register(opts.Registerer, histogram).(*prometheus.HistogramVec),
	}
}

// register registers c on r. If an identical collector is already registered
// (AlreadyRegisteredError), the existing collector is returned so that the
// wrapper can be constructed more than once without panicking.
func register(r prometheus.Registerer, c prometheus.Collector) prometheus.Collector {
	if err := r.Register(c); err != nil {
		if are, ok := err.(prometheus.AlreadyRegisteredError); ok {
			return are.ExistingCollector
		}
		// Any other registration error is a programming mistake (e.g.
		// inconsistent label dimensions) and should surface loudly.
		panic(err)
	}
	return c
}

// status returns "success" or "fail" depending on whether err is nil.
// Using a fixed, low-cardinality set keeps Prometheus memory bounded.
func status(err error) string {
	if err != nil {
		return "fail"
	}
	return "success"
}
