package api

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	BackupFailuresTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "arch_shelf_backup_failures_total",
		Help: "Number of OSS backup failures during upload/delete.",
	})

	ReconcileRestoredTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "arch_shelf_reconcile_restored_total",
		Help: "Number of files restored from OSS during reconcile.",
	})

	ReconcileLastSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "arch_shelf_reconcile_last_success_timestamp",
		Help: "Unix timestamp of the last successful reconcile run.",
	})

	PagesGauge = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "arch_shelf_pages",
		Help: "Total number of HTML pages on NAS.",
	})

	RequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "arch_shelf_requests_total",
		Help: "HTTP requests by method, path pattern and status.",
	}, []string{"method", "pattern", "status"})
)
