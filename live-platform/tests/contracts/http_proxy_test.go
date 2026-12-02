package contracts_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/example/live-platform/internal/auth"
	"github.com/example/live-platform/internal/commerceapi"
	"github.com/example/live-platform/internal/gateway"
	"github.com/example/live-platform/internal/httpapi"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestGatewayAndServicesKeepAuthenticationContractOverHTTP(t *testing.T) {
	tokens := auth.NewTokenManager("contract-test-secret", time.Hour)
	identity := httptest.NewServer(httpapi.NewIdentityRoom(httpapi.Deps{Log: testLogger(), AppTokens: tokens}))
	interaction := httptest.NewServer(httpapi.NewInteraction(httpapi.Deps{Log: testLogger(), AppTokens: tokens}))
	commerce := httptest.NewServer(commerceapi.New(commerceapi.Deps{Log: testLogger(), Tokens: tokens}).Handler())
	t.Cleanup(identity.Close)
	t.Cleanup(interaction.Close)
	t.Cleanup(commerce.Close)

	gatewayServer, err := gateway.New(gateway.Deps{
		Log: testLogger(), IdentityRoomURL: identity.URL, InteractionURL: interaction.URL, CommerceURL: commerce.URL, QueryURL: identity.URL,
		FluxFeedURL: identity.URL, InternalToken: "contract-internal", BridgeJWTSecret: "contract-secret", BridgeTokenTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	edge := httptest.NewServer(gatewayServer.Handler())
	t.Cleanup(edge.Close)

	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me"},
		{http.MethodPost, "/api/v1/rooms/9/join"},
		{http.MethodGet, "/api/v1/wallet"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, edge.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			var body map[string]any
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusUnauthorized || body["code"] != "UNAUTHORIZED" {
				t.Fatalf("status=%d body=%v", res.StatusCode, body)
			}
		})
	}
}

type observedRequest struct {
	path, authorization, idempotencyKey, requestID, userID, body string
}

func TestGatewayPreservesUpstreamHTTPContract(t *testing.T) {
	var mu sync.Mutex
	observed := map[string]observedRequest{}
	upstream := func(name string, status int, code string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name == "video" && r.URL.Path == "/api/users/me" {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "account": "contract@example.com", "nickname": "contract"})
				return
			}
			if name == "identity" && r.URL.Path == "/internal/v1/users/fluxfeed-sync" {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "username": "fluxfeed:9", "nickname": "contract"})
				return
			}
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			observed[name] = observedRequest{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key"), r.Header.Get("X-Request-ID"), r.Header.Get("X-User-ID"), string(raw)}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": name})
		}))
	}
	identity := upstream("identity", http.StatusConflict, "USERNAME_TAKEN")
	interaction := upstream("interaction", http.StatusUnprocessableEntity, "SENSITIVE_CONTENT")
	commerce := upstream("commerce", http.StatusTooManyRequests, "GIFT_RATE_LIMITED")
	query := upstream("query", http.StatusServiceUnavailable, "STATS_UNAVAILABLE")
	video := upstream("video", http.StatusCreated, "VIDEO_CREATED")
	t.Cleanup(identity.Close)
	t.Cleanup(interaction.Close)
	t.Cleanup(commerce.Close)
	t.Cleanup(query.Close)
	t.Cleanup(video.Close)

	gatewayServer, err := gateway.New(gateway.Deps{
		Log: testLogger(), IdentityRoomURL: identity.URL, InteractionURL: interaction.URL, CommerceURL: commerce.URL, QueryURL: query.URL,
		FluxFeedURL: video.URL, InternalToken: "contract-internal", BridgeJWTSecret: "contract-secret", BridgeTokenTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	edge := httptest.NewServer(gatewayServer.Handler())
	t.Cleanup(edge.Close)

	cases := []struct {
		name, path, body, code string
		status                 int
	}{
		{"interaction", "/api/v1/rooms/9/danmaku", `{"content":"blocked"}`, "SENSITIVE_CONTENT", http.StatusUnprocessableEntity},
		{"commerce", "/api/v1/rooms/9/gifts", `{"gift_id":1,"count":1,"expected_user_id":9}`, "GIFT_RATE_LIMITED", http.StatusTooManyRequests},
		{"query", "/api/v1/rooms/9/stats", `{"unused":true}`, "STATS_UNAVAILABLE", http.StatusServiceUnavailable},
		{"video", "/api/v1/videos", `{"title":"clip"}`, "VIDEO_CREATED", http.StatusCreated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodPost
			if tc.name == "query" {
				method = http.MethodGet
			}
			req, err := http.NewRequest(method, edge.URL+tc.path, bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer opaque-contract-token")
			req.Header.Set("Idempotency-Key", "idem-1")
			req.Header.Set("X-Request-ID", "request-contract-1")
			req.Header.Set("X-User-ID", "forged")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			var body map[string]any
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.status || body["code"] != tc.code || res.Header.Get("X-Request-ID") != "request-contract-1" {
				t.Fatalf("status=%d body=%v request_id=%q", res.StatusCode, body, res.Header.Get("X-Request-ID"))
			}
			mu.Lock()
			got := observed[tc.name]
			mu.Unlock()
			wantPath := tc.path
			if tc.name == "video" {
				wantPath = "/api/videos"
			}
			if got.path != wantPath || got.idempotencyKey != "idem-1" || got.requestID != "request-contract-1" || got.userID != "" || got.body != tc.body {
				t.Fatalf("upstream request changed: %+v", got)
			}
			if tc.name == "interaction" || tc.name == "commerce" {
				if got.authorization == "Bearer opaque-contract-token" || got.authorization == "" {
					t.Fatalf("protected LUMI route kept FluxFeed token: %+v", got)
				}
			} else if got.authorization != "Bearer opaque-contract-token" {
				t.Fatalf("FluxFeed/query route changed caller token: %+v", got)
			}
		})
	}
}

func TestGatewayDoesNotExposeInternalRoutes(t *testing.T) {
	server, err := gateway.New(gateway.Deps{
		Log: testLogger(), IdentityRoomURL: "http://127.0.0.1:1", InteractionURL: "http://127.0.0.1:1",
		CommerceURL: "http://127.0.0.1:1", QueryURL: "http://127.0.0.1:1", FluxFeedURL: "http://127.0.0.1:1",
		InternalToken: "contract-internal", BridgeJWTSecret: "contract-secret", BridgeTokenTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/internal/v1/users/1", nil)
	res := httptest.NewRecorder()
	server.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("status=%d want 404", res.Code)
	}
}
