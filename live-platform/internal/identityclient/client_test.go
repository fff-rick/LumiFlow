package identityclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/example/live-platform/internal/room"
)

func TestGetRoomAccessUsesSingleRequest(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet {
			t.Fatalf("method=%s", r.Method)
		}
		if r.URL.Path != "/internal/v1/rooms/12/access/34" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("X-Internal-Token") != "service-secret" {
			t.Fatalf("internal token=%q", r.Header.Get("X-Internal-Token"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"room":{"room_id":12,"status":"LIVING"},"banned":false,"muted":true}`))
	}))
	defer server.Close()

	access, err := NewInternal(server.URL, "service-secret").GetRoomAccess(context.Background(), 12, 34)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests=%d", calls.Load())
	}
	if access.Room.ID != 12 || access.Room.Status != room.StatusLiving || access.Banned || !access.Muted {
		t.Fatalf("access=%+v", access)
	}
}

func TestUserDecodesInternalStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/users/42" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if r.Header.Get("X-Internal-Token") != "service-secret" {
			t.Fatalf("internal token=%q", r.Header.Get("X-Internal-Token"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"nickname":"viewer","avatar":"avatar.png","status":2}`))
	}))
	defer server.Close()

	user, err := NewInternal(server.URL, "service-secret").User(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != 42 || user.Nickname != "viewer" || user.Status != 2 {
		t.Fatalf("user=%+v", user)
	}
}

func TestPingUsesIdentityHealthEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/health" {
			t.Fatalf("request=%s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	if err := NewInternal(server.URL, "service-secret").Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}
