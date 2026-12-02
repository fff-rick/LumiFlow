package querymodel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/example/live-platform/internal/auth"
	"github.com/example/live-platform/internal/room"
	"github.com/example/live-platform/internal/stats"
)

type DB interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Repository struct{ db DB }

func NewRepository(db DB) *Repository { return &Repository{db: db} }

func (r *Repository) Get(ctx context.Context, id int64) (room.Room, error) {
	return scanRoom(r.db.QueryRowContext(ctx, `
SELECT r.room_id,r.anchor_id,COALESCE(u.nickname,''),r.title,r.status,r.started_at,r.ended_at,r.created_at
FROM room_card_projection r
LEFT JOIN user_display_projection u ON u.user_id=r.anchor_id
WHERE r.room_id=? LIMIT 1`, id))
}

func (r *Repository) List(ctx context.Context, status room.Status, limit int) ([]room.Room, error) {
	if status != "" && status != room.StatusPreparing && status != room.StatusLiving && status != room.StatusClosed {
		return nil, fmt.Errorf("%w: unsupported room status", room.ErrInvalidInput)
	}
	if limit <= 0 || limit > 100 {
		limit = 24
	}
	query := `
SELECT r.room_id,r.anchor_id,COALESCE(u.nickname,''),r.title,r.status,r.started_at,r.ended_at,r.created_at
FROM room_card_projection r
LEFT JOIN user_display_projection u ON u.user_id=r.anchor_id`
	args := make([]any, 0, 2)
	if status != "" {
		query += ` WHERE r.status=?`
		args = append(args, status)
	}
	query += ` ORDER BY COALESCE(r.started_at,r.created_at) DESC,r.room_id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]room.Room, 0, limit)
	for rows.Next() {
		value, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, value)
	}
	return items, rows.Err()
}

type scanner interface {
	Scan(...any) error
}

func scanRoom(row scanner) (room.Room, error) {
	var value room.Room
	var started, ended sql.NullTime
	err := row.Scan(&value.ID, &value.AnchorID, &value.AnchorNickname, &value.Title, &value.Status, &started, &ended, &value.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return room.Room{}, room.ErrNotFound
	}
	if err != nil {
		return room.Room{}, err
	}
	if started.Valid {
		value.StartedAt = &started.Time
	}
	if ended.Valid {
		value.EndedAt = &ended.Time
	}
	return value, nil
}

func (r *Repository) Snapshot(ctx context.Context, roomID int64) (stats.Snapshot, error) {
	var snapshot stats.Snapshot
	err := r.db.QueryRowContext(ctx, `
SELECT viewer_count,like_count FROM room_stats_projection WHERE room_id=? LIMIT 1`, roomID).
		Scan(&snapshot.ViewerCount, &snapshot.LikeCount)
	if errors.Is(err, sql.ErrNoRows) {
		return stats.Snapshot{}, nil
	}
	return snapshot, err
}

func (r *Repository) User(ctx context.Context, id int64) (auth.User, error) {
	var u auth.User
	err := r.db.QueryRowContext(ctx, `
SELECT user_id, nickname, avatar, status, created_at
FROM user_display_projection WHERE user_id=? LIMIT 1`, id).
		Scan(&u.ID, &u.Nickname, &u.Avatar, &u.Status, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.User{}, auth.ErrUserNotFound
	}
	return u, err
}
