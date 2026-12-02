CREATE TABLE IF NOT EXISTS query.room_card_projection (
    room_id BIGINT PRIMARY KEY,
    anchor_id BIGINT NOT NULL,
    title VARCHAR(100) NOT NULL,
    status VARCHAR(16) NOT NULL,
    started_at DATETIME(3) NULL,
    ended_at DATETIME(3) NULL,
    created_at DATETIME(3) NOT NULL,
    aggregate_version BIGINT NOT NULL DEFAULT 0,
    projected_at DATETIME(3) NOT NULL,
    KEY idx_query_room_status_started(status, started_at, room_id),
    KEY idx_query_room_anchor(anchor_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS query.room_stats_projection (
    room_id BIGINT PRIMARY KEY,
    viewer_count BIGINT NOT NULL DEFAULT 0,
    like_count BIGINT NOT NULL DEFAULT 0,
    projected_at DATETIME(3) NOT NULL,
    CHECK (viewer_count >= 0),
    CHECK (like_count >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT IGNORE INTO query.room_card_projection(room_id, anchor_id, title, status, started_at, ended_at, created_at, aggregate_version, projected_at)
SELECT r.id, r.anchor_id, r.title, r.status, r.started_at, r.ended_at, r.created_at,
       COALESCE((SELECT MAX(o.id) FROM room.outbox_events o WHERE o.aggregate_type='ROOM' AND o.aggregate_id=CAST(r.id AS CHAR)), 0),
       r.updated_at
FROM room.live_rooms r;

INSERT IGNORE INTO query.room_stats_projection(room_id, viewer_count, like_count, projected_at)
SELECT room_id, 0, like_count, updated_at
FROM query.room_like_snapshots;
