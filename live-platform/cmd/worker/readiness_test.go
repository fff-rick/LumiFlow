package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/live-platform/internal/observability"
)

type fakePinger struct{ err error }

func (p fakePinger) Ping(context.Context) error { return p.err }

type fakeReadyConsumer struct{ err error }

func (c fakeReadyConsumer) Readiness(context.Context, int64) error { return c.err }

func TestWorkerReadyChecksDependenciesAndConsumers(t *testing.T) {
	readiness := newWorkerReadiness(100)
	readiness.AddDependency("mysql", fakePinger{})
	readiness.AddConsumer("query-projection", fakeReadyConsumer{})
	server := newMetricsServer(":0", observability.NewMetrics("worker-readiness-test"), []string{"query-message-projection"}, readiness)

	recorder := httptest.NewRecorder()
	server.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"status":"ready"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestWorkerReadyReportsFailedComponentNames(t *testing.T) {
	readiness := newWorkerReadiness(100)
	readiness.AddDependency("redis", fakePinger{err: errors.New("unavailable")})
	readiness.AddConsumer("gift-consumer", fakeReadyConsumer{err: errors.New("lagging")})
	server := newMetricsServer(":0", observability.NewMetrics("worker-not-ready-test"), []string{"gift-consumer"}, readiness)

	recorder := httptest.NewRecorder()
	server.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ready", nil))
	body := recorder.Body.String()
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"status":"not_ready"`) || !strings.Contains(body, `"failed":["redis","gift-consumer"]`) {
		t.Fatalf("status=%d body=%s", recorder.Code, body)
	}

	health := httptest.NewRecorder()
	server.Handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"status":"ok"`) {
		t.Fatalf("health status=%d body=%s", health.Code, health.Body.String())
	}
}
