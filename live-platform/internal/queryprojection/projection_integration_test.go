package queryprojection_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/example/live-platform/internal/querymodel"
	"github.com/example/live-platform/internal/queryprojection"
	"github.com/example/live-platform/internal/room"
	"github.com/go-sql-driver/mysql"
)

func TestQueryProjectionsWithRealMySQL(t *testing.T) {
	dsn := os.Getenv("P6_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("P6_MYSQL_TEST_DSN is not set; use a dedicated test MySQL instance")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName, cfg.ParseTime = "", true
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := fmt.Sprintf("lumiflow_p6_test_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := admin.ExecContext(cleanup, "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	}()
	cfg.DBName = name
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// Exercise the shipped table definitions without touching source schemas or existing data.
	for _, file := range []string{"019_query_event_projections.sql", "020_query_room_stats_projections.sql"} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(migration), ";") {
			statement = strings.TrimSpace(statement)
			if strings.HasPrefix(statement, "CREATE TABLE") {
				if _, err := db.ExecContext(ctx, strings.ReplaceAll(statement, "query.", "")); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	projector := queryprojection.NewRepository(db)
	reader := querymodel.NewRepository(db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := projector.UpsertUser(ctx, queryprojection.User{ID: 7, Nickname: "主播", Status: 1, CreatedAt: now, UpdatedAt: now, ProjectedAt: now}); err != nil {
		t.Fatal(err)
	}
	card := queryprojection.Room{ID: 9, AnchorID: 7, Title: "current", Status: "LIVING", StartedAt: &now, CreatedAt: now, AggregateVersion: 20, ProjectedAt: now}
	if err := projector.UpsertRoom(ctx, card); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int64{19, 20, 0} {
		stale := card
		stale.Title, stale.Status, stale.AggregateVersion = "stale", "CLOSED", version
		if err := projector.UpsertRoom(ctx, stale); err != nil {
			t.Fatal(err)
		}
	}
	got, err := reader.Get(ctx, 9)
	if err != nil || got.Title != "current" || got.Status != room.StatusLiving || got.AnchorNickname != "主播" {
		t.Fatalf("stale event changed card or join failed: %+v, %v", got, err)
	}
	for _, state := range []queryprojection.Stats{
		{RoomID: 9, ViewerCount: 2, LikeCount: 12, ProjectedAt: now},
		{RoomID: 9, ViewerCount: 99, LikeCount: 99, ProjectedAt: now.Add(-time.Second)},
		{RoomID: 9, ViewerCount: 2, LikeCount: 12, ProjectedAt: now},
	} {
		if err := projector.UpsertStats(ctx, state); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := reader.Snapshot(ctx, 9)
	if err != nil || snapshot.ViewerCount != 2 || snapshot.LikeCount != 12 {
		t.Fatalf("stale/duplicate stats changed snapshot: %+v, %v", snapshot, err)
	}
	card.Status, card.AggregateVersion = "CLOSED", 21
	if err := projector.UpsertRoom(ctx, card); err != nil {
		t.Fatal(err)
	}
	items, err := reader.List(ctx, room.StatusLiving, 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("closed room still listed as living: %+v, %v", items, err)
	}
	items, err = reader.List(ctx, room.StatusClosed, 10)
	if err != nil || len(items) != 1 || items[0].ID != 9 {
		t.Fatalf("closed room missing: %+v, %v", items, err)
	}
	if _, err := reader.List(ctx, "invalid", 10); !errors.Is(err, room.ErrInvalidInput) {
		t.Fatalf("invalid status accepted: %v", err)
	}
	if _, err := reader.Get(ctx, 404); !errors.Is(err, room.ErrNotFound) {
		t.Fatalf("missing room: %v", err)
	}
	if missing, err := reader.Snapshot(ctx, 404); err != nil || missing.ViewerCount != 0 || missing.LikeCount != 0 {
		t.Fatalf("missing stats: %+v, %v", missing, err)
	}
}
