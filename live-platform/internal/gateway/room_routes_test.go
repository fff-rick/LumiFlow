package gateway

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoomReadsUseQueryWhileControlReadsUseRoom(t *testing.T) {
	roomHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("room")) })
	queryHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("query")) })
	noop := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	server := &Server{log: slog.New(slog.NewTextHandler(io.Discard, nil)), mux: http.NewServeMux()}
	server.routes(noop, roomHandler, noop, noop, noop, queryHandler, noop, noop)

	for _, path := range []string{"/api/v1/rooms", "/api/v1/rooms/7"} {
		response := httptest.NewRecorder()
		server.mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Body.String() != "query" {
			t.Fatalf("GET %s routed to %q", path, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	server.mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/rooms/7/playback", nil))
	if response.Body.String() != "room" {
		t.Fatalf("playback routed to %q", response.Body.String())
	}
}
