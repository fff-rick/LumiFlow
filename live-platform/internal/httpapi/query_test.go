package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/live-platform/internal/room"
	"github.com/example/live-platform/internal/stats"
)

type queryRoomReader struct{ value room.Room }

func (r queryRoomReader) Get(context.Context, int64) (room.Room, error) { return r.value, nil }
func (r queryRoomReader) List(context.Context, room.Status, int) ([]room.Room, error) {
	return []room.Room{r.value}, nil
}

type queryStatsStore struct{ value stats.Snapshot }

func (s queryStatsStore) Snapshot(context.Context, int64) (stats.Snapshot, error) {
	return s.value, nil
}

func TestQueryServesProjectedRoomCardsAndStats(t *testing.T) {
	rooms := queryRoomReader{value: room.Room{ID: 9, AnchorID: 8, AnchorNickname: "anchor", Title: "live", Status: room.StatusLiving}}
	handler := NewQuery(Deps{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), RoomReader: rooms,
		Stats: stats.NewService(queryStatsStore{value: stats.Snapshot{ViewerCount: 20, LikeCount: 30}}),
	})

	for path, fragments := range map[string][]string{
		"/api/v1/rooms":         {`"room_id":9`, `"anchor_nickname":"anchor"`, `"viewer_count":20`, `"like_count":30`},
		"/api/v1/rooms/9":       {`"room_id":9`, `"anchor_nickname":"anchor"`, `"title":"live"`},
		"/api/v1/rooms/9/stats": {`"viewer_count":20`, `"like_count":30`},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, response.Code, response.Body.String())
		}
		for _, fragment := range fragments {
			if !strings.Contains(response.Body.String(), fragment) {
				t.Fatalf("GET %s body=%s missing %s", path, response.Body.String(), fragment)
			}
		}
	}
}
