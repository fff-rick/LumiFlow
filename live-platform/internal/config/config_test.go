package config

import (
	"testing"
	"time"
)

func TestMySQLPoolDefaults(t *testing.T) {
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "")
	t.Setenv("MYSQL_MAX_IDLE_CONNS", "")
	t.Setenv("MYSQL_CONN_MAX_LIFETIME", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MySQL.MaxOpenConns != 40 || cfg.MySQL.MaxIdleConns != 20 {
		t.Fatalf("unexpected pool defaults: open=%d idle=%d", cfg.MySQL.MaxOpenConns, cfg.MySQL.MaxIdleConns)
	}
	if got := cfg.MySQL.ConnMaxLifetime.String(); got != "30m0s" {
		t.Fatalf("unexpected conn lifetime: %s", got)
	}
}

func TestMySQLPoolOverrides(t *testing.T) {
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "80")
	t.Setenv("MYSQL_MAX_IDLE_CONNS", "40")
	t.Setenv("MYSQL_CONN_MAX_LIFETIME", "10m")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MySQL.MaxOpenConns != 80 || cfg.MySQL.MaxIdleConns != 40 {
		t.Fatalf("unexpected pool overrides: open=%d idle=%d", cfg.MySQL.MaxOpenConns, cfg.MySQL.MaxIdleConns)
	}
	if got := cfg.MySQL.ConnMaxLifetime.String(); got != "10m0s" {
		t.Fatalf("unexpected conn lifetime: %s", got)
	}
}

func TestMySQLIdleCannotExceedOpen(t *testing.T) {
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "20")
	t.Setenv("MYSQL_MAX_IDLE_CONNS", "21")
	if _, err := Load(); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestRecordingArchiveConfig(t *testing.T) {
	t.Setenv("MEDIA_RECORDING_ARCHIVE_ENABLED", "true")
	t.Setenv("MEDIA_RECORDING_ARCHIVE_BASE_URL", "http://localhost:9000/recordings")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Media.RecordingArchiveEnabled || cfg.Media.RecordingArchiveBaseURL != "http://localhost:9000/recordings" {
		t.Fatalf("media config=%+v", cfg.Media)
	}
}

func TestRecordingArchiveRequiresPublicBaseURL(t *testing.T) {
	t.Setenv("MEDIA_RECORDING_ARCHIVE_ENABLED", "true")
	t.Setenv("MEDIA_RECORDING_ARCHIVE_BASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected archive base URL validation error")
	}
}

func TestWorkerRoleDefaults(t *testing.T) {
	t.Setenv("WORKER_ROLES", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"stats", "like-snapshot", "outbox", "identity-outbox", "room-outbox", "gift-consumer", "danmaku-consumer", "identity-projection", "video-projection", "interaction-projection", "commerce-projection", "presence-access-projection", "room-identity-projection", "query-message-projection"}
	if len(cfg.Worker.Roles) != len(want) {
		t.Fatalf("unexpected worker role count: %v", cfg.Worker.Roles)
	}
	for i := range want {
		if cfg.Worker.Roles[i] != want[i] {
			t.Fatalf("unexpected worker roles: %v", cfg.Worker.Roles)
		}
	}
}

func TestWorkerRoleValidation(t *testing.T) {
	t.Setenv("WORKER_ROLES", "stats,unknown")
	if _, err := Load(); err == nil {
		t.Fatal("expected unsupported worker role error")
	}
}

func TestKafkaSASLRequiresCredentials(t *testing.T) {
	t.Setenv("KAFKA_SASL_MECHANISM", "scram-sha-256")
	t.Setenv("KAFKA_SASL_USERNAME", "")
	t.Setenv("KAFKA_SASL_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected SASL credential validation error")
	}
}

func TestStatsOnlyWorkerRequiresKafkaCredentials(t *testing.T) {
	t.Setenv("WORKER_ROLES", "stats")
	t.Setenv("KAFKA_SASL_MECHANISM", "scram-sha-512")
	t.Setenv("KAFKA_SASL_USERNAME", "")
	t.Setenv("KAFKA_SASL_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected stats worker to require Kafka credentials")
	}
}

func TestVideoProjectionWorkerRequiresKafkaCredentials(t *testing.T) {
	t.Setenv("WORKER_ROLES", "video-projection")
	t.Setenv("KAFKA_SASL_MECHANISM", "scram-sha-512")
	t.Setenv("KAFKA_SASL_USERNAME", "")
	t.Setenv("KAFKA_SASL_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected video projection worker to require Kafka credentials")
	}
}

func TestRoomOutboxWorkerRequiresKafkaCredentials(t *testing.T) {
	t.Setenv("WORKER_ROLES", "room-outbox")
	t.Setenv("KAFKA_SASL_MECHANISM", "scram-sha-512")
	t.Setenv("KAFKA_SASL_USERNAME", "")
	t.Setenv("KAFKA_SASL_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected room outbox worker to require Kafka credentials")
	}
}

func TestKafkaConsumerRetryPolicy(t *testing.T) {
	t.Setenv("KAFKA_CONSUMER_MAX_RETRIES", "")
	t.Setenv("KAFKA_CONSUMER_RETRY_BACKOFF", "")
	t.Setenv("KAFKA_CONSUMER_RETRY_MAX_BACKOFF", "")
	t.Setenv("KAFKA_CONSUMER_MAX_READY_LAG", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Kafka.ConsumerMaxRetries != 6 || cfg.Kafka.ConsumerRetryBackoff != time.Second || cfg.Kafka.ConsumerRetryMaxBackoff != 10*time.Second {
		t.Fatalf("retry policy=%+v", cfg.Kafka)
	}
	if cfg.Kafka.ConsumerMaxReadyLag != 1000 {
		t.Fatalf("ready lag=%d want 1000", cfg.Kafka.ConsumerMaxReadyLag)
	}

	t.Setenv("KAFKA_CONSUMER_RETRY_BACKOFF", "3s")
	t.Setenv("KAFKA_CONSUMER_RETRY_MAX_BACKOFF", "2s")
	if _, err := Load(); err == nil {
		t.Fatal("expected max backoff validation error")
	}

	t.Setenv("KAFKA_CONSUMER_RETRY_BACKOFF", "1s")
	t.Setenv("KAFKA_CONSUMER_RETRY_MAX_BACKOFF", "10s")
	t.Setenv("KAFKA_CONSUMER_MAX_READY_LAG", "-1")
	if _, err := Load(); err == nil {
		t.Fatal("expected max ready lag validation error")
	}
}

func TestProjectionModeDefaultsToShadowAndAcceptsPrefer(t *testing.T) {
	t.Setenv("PROJECTION_MODE", "")
	t.Setenv("INTERACTION_PROJECTION_MODE", "")
	t.Setenv("COMMERCE_PROJECTION_MODE", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.Projection.InteractionMode != "shadow" || cfg.Projection.CommerceMode != "shadow" {
		t.Fatalf("modes=%+v want shadow", cfg.Projection)
	}

	t.Setenv("PROJECTION_MODE", "prefer")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load prefer: %v", err)
	}
	if cfg.Projection.InteractionMode != "prefer" || cfg.Projection.CommerceMode != "prefer" {
		t.Fatalf("modes=%+v want prefer", cfg.Projection)
	}
}

func TestProjectionModesCanRollOutIndependently(t *testing.T) {
	t.Setenv("PROJECTION_MODE", "shadow")
	t.Setenv("INTERACTION_PROJECTION_MODE", "prefer")
	t.Setenv("COMMERCE_PROJECTION_MODE", "shadow")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Projection.InteractionMode != "prefer" || cfg.Projection.CommerceMode != "shadow" {
		t.Fatalf("modes=%+v", cfg.Projection)
	}
}

func TestProjectionModeRejectsUnknownValue(t *testing.T) {
	t.Setenv("PROJECTION_MODE", "both")
	if _, err := Load(); err == nil {
		t.Fatal("expected projection mode validation error")
	}
}

func TestGatewayConfigDoesNotRequireBusinessDependencies(t *testing.T) {
	t.Setenv("MYSQL_MAX_OPEN_CONNS", "invalid")
	t.Setenv("KAFKA_BROKERS", "")
	t.Setenv("KAFKA_SASL_MECHANISM", "invalid")
	t.Setenv("COMMERCE_BASE_URL", "http://commerce:8081")
	t.Setenv("INTERACTION_BASE_URL", "http://interaction:8082")
	t.Setenv("IDENTITY_ROOM_BASE_URL", "http://identity-room:8083")
	t.Setenv("QUERY_BASE_URL", "http://query:8084")
	t.Setenv("FLUXFEED_BASE_URL", "http://fluxfeed:8080")
	cfg, err := LoadGateway()
	if err != nil {
		t.Fatalf("LoadGateway: %v", err)
	}
	if cfg.Query.BaseURL != "http://query:8084" {
		t.Fatalf("unexpected query target %q", cfg.Query.BaseURL)
	}
	if cfg.Auth.FluxFeedBaseURL != "http://fluxfeed:8080" {
		t.Fatalf("unexpected FluxFeed target %q", cfg.Auth.FluxFeedBaseURL)
	}
}
