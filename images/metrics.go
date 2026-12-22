package images

import "github.com/prometheus/client_golang/prometheus"

var (
	metricBuilt = register(prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "asparges_images_variants_built_total",
		Help: "Variant files written.",
	}, []string{"kind", "format"}))
	metricBuildErrors = register(prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "asparges_images_build_errors_total",
		Help: "Variant group builds of stored photos that left at least one file unbuilt.",
	}, []string{"kind"}))
	metricBuildSeconds = register(prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "asparges_images_build_seconds",
		Help:    "Time to build one group: one photo, one kind, its missing files.",
		Buckets: prometheus.ExponentialBuckets(0.25, 2, 10),
	}, []string{"kind"}))
	metricQueue = register(prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "asparges_images_queue_length",
		Help: "Photos waiting for their variants to be built.",
	}))
)

// Every series of the counters starts at zero: a counter that appears at 1
// shows no increase(), so the first build failure would raise no alert.
func init() {
	for _, k := range kinds {
		metricBuildErrors.WithLabelValues(string(k))

		for _, f := range formats {
			metricBuilt.WithLabelValues(string(k), string(f))
		}
	}
}

// register adds c to the default registry, which the service serves on
// /metrics.
func register[C prometheus.Collector](c C) C {
	prometheus.MustRegister(c)
	return c
}
