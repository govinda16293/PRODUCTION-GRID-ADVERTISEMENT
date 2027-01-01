package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	requests = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "api_request_seconds", Help: "Time to answer a request.", Buckets: prometheus.DefBuckets,
	}, []string{"route", "status"})
	credits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "api_topup_reports_total", Help: "Payments reported by Razorpay, by what was done with them.",
	}, []string{"result"})
	refunds = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "api_refund_reports_total", Help: "Refunds reported by Razorpay, by what was done with them.",
	}, []string{"result"})
	jobFailures = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "api_job_failures_total", Help: "Background jobs that failed.",
	}, []string{"job"})
	walletMismatch = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "api_wallets_not_matching_ledger", Help: "Wallets whose balance differs from the ledger. Must be 0.",
	})
	sitesHeld = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "api_sites_held", Help: "Websites on hold for strange clicks, waiting for an admin.",
	})
	mailWaiting = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "api_mail_waiting", Help: "Emails not sent yet.",
	})
)

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func measured(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, sw := time.Now(), &statusWriter{w, http.StatusOK}
		next.ServeHTTP(sw, r)
		route := r.Pattern // the route, not the address, so there are few of them
		if route == "" {
			route = "none"
		}
		requests.WithLabelValues(route, strconv.Itoa(sw.status)).Observe(time.Since(start).Seconds())
	})
}
