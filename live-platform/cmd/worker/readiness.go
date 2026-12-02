package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/example/live-platform/internal/observability"
)

type dependencyPinger interface {
	Ping(context.Context) error
}

type readyConsumer interface {
	Readiness(context.Context, int64) error
}

type namedDependency struct {
	name   string
	pinger dependencyPinger
}

type namedConsumer struct {
	name     string
	consumer readyConsumer
}

type workerReadiness struct {
	maxConsumerLag int64
	dependencies   []namedDependency
	consumers      []namedConsumer
}

func newWorkerReadiness(maxConsumerLag int64) *workerReadiness {
	return &workerReadiness{maxConsumerLag: maxConsumerLag}
}

func (r *workerReadiness) AddDependency(name string, pinger dependencyPinger) {
	r.dependencies = append(r.dependencies, namedDependency{name: name, pinger: pinger})
}

func (r *workerReadiness) AddConsumer(name string, consumer readyConsumer) {
	r.consumers = append(r.consumers, namedConsumer{name: name, consumer: consumer})
}

func (r *workerReadiness) failures(ctx context.Context) []string {
	failed := make([]string, 0)
	for _, dependency := range r.dependencies {
		if err := dependency.pinger.Ping(ctx); err != nil {
			failed = append(failed, dependency.name)
		}
	}
	for _, consumer := range r.consumers {
		if err := consumer.consumer.Readiness(ctx, r.maxConsumerLag); err != nil {
			failed = append(failed, consumer.name)
		}
	}
	return failed
}

type workerStatus struct {
	Status    string   `json:"status"`
	Service   string   `json:"service"`
	Milestone string   `json:"milestone"`
	Roles     string   `json:"roles"`
	Failed    []string `json:"failed,omitempty"`
}

func newMetricsServer(addr string, metrics *observability.Metrics, roles []string, readiness *workerReadiness) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics.Handler())
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeWorkerStatus(w, http.StatusOK, workerStatus{Status: "ok", Service: "live-worker", Milestone: "M8", Roles: strings.Join(roles, ",")})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, request *http.Request) {
		ctx, cancel := context.WithTimeout(request.Context(), 800*time.Millisecond)
		defer cancel()
		failed := readiness.failures(ctx)
		if len(failed) > 0 {
			writeWorkerStatus(w, http.StatusServiceUnavailable, workerStatus{Status: "not_ready", Service: "live-worker", Milestone: "M8", Roles: strings.Join(roles, ","), Failed: failed})
			return
		}
		writeWorkerStatus(w, http.StatusOK, workerStatus{Status: "ready", Service: "live-worker", Milestone: "M8", Roles: strings.Join(roles, ",")})
	})
	return &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second}
}

func writeWorkerStatus(w http.ResponseWriter, status int, payload workerStatus) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
