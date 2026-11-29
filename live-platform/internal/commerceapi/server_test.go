package commerceapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/live-platform/internal/auth"
)

func TestGiftRejectsAccountSwitchBeforeBusinessWrite(t *testing.T) {
	tokens := auth.NewTokenManager("test-secret", time.Minute)
	token, _, err := tokens.Issue(8)
	if err != nil {
		t.Fatal(err)
	}
	// Nil business dependencies ensure a mismatched actor cannot reach gift creation.
	server := New(Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Tokens: tokens})
	for _, body := range []string{
		`{"gift_id":1,"count":1,"expected_user_id":7}`,
		`{"gift_id":1,"count":1,"expected_user_id":0}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/rooms/9/gifts", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Idempotency-Key", "request-123")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "GIFT_USER_CHANGED") {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
	}
}
