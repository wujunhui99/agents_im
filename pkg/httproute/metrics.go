package routes

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/wujunhui99/agents_im/pkg/observability"
)

const (
	// MetricConfigReloadTotal counts route-table reload attempts by result.
	MetricConfigReloadTotal = "gateway_config_reload_total"
	// MetricConfigVersion is the currently live route-table version.
	MetricConfigVersion = "gateway_config_version"
)

const (
	reloadResultSuccess = "success"
	reloadResultFailure = "failure"
)

var (
	configReloadTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricConfigReloadTotal,
		Help: "Gateway route-table reload attempts by result (success/failure).",
	}, []string{"result"})

	configVersion = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricConfigVersion,
		Help: "Currently live gateway route-table version.",
	})
)

func init() {
	observability.RegisterCollectors(configReloadTotal, configVersion)
}

func recordReload(success bool) {
	if success {
		configReloadTotal.WithLabelValues(reloadResultSuccess).Inc()
		return
	}
	configReloadTotal.WithLabelValues(reloadResultFailure).Inc()
}

func setConfigVersion(version int) {
	configVersion.Set(float64(version))
}
