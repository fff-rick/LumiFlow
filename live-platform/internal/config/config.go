package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTP          HTTPConfig
	Commerce      CommerceConfig
	Interaction   InteractionConfig
	Presence      PresenceConfig
	Identity      IdentityConfig
	Room          RoomConfig
	IdentityRoom  IdentityRoomConfig
	Query         QueryConfig
	MySQL         MySQLConfig
	Databases     DatabaseConfig
	Redis         RedisConfig
	Centrifugo    CentrifugoConfig
	Auth          AuthConfig
	Danmaku       DanmakuConfig
	Like          LikeConfig
	Gift          GiftConfig
	Engagement    EngagementConfig
	Wallet        WalletConfig
	Kafka         KafkaConfig
	Outbox        OutboxConfig
	Observability ObservabilityConfig
	Traffic       TrafficConfig
	Worker        WorkerConfig
	Projection    ProjectionConfig
	Media         MediaConfig
}

type HTTPConfig struct{ Addr string }

type GatewayConfig struct {
	HTTP          HTTPConfig
	Commerce      CommerceConfig
	Interaction   InteractionConfig
	Presence      PresenceConfig
	Identity      IdentityConfig
	Room          RoomConfig
	IdentityRoom  IdentityRoomConfig
	Query         QueryConfig
	Auth          AuthConfig
	Observability ObservabilityConfig
}

// CommerceConfig keeps the public routing switch separate from the commerce
// process listener. An empty BaseURL leaves live-api on the local fallback,
// allowing a route-by-route rollback during the Stage 2 migration.
type CommerceConfig struct {
	HTTPAddr string
	BaseURL  string
}

// InteractionConfig controls the Stage 3 strangler route. BaseURL is empty
// during rollback, which leaves the existing in-process handlers active.
type InteractionConfig struct {
	HTTPAddr string
	BaseURL  string
}
type PresenceConfig struct{ HTTPAddr, BaseURL string }
type IdentityConfig struct{ HTTPAddr, BaseURL string }
type RoomConfig struct{ HTTPAddr, BaseURL string }
type IdentityRoomConfig struct{ HTTPAddr, BaseURL string }
type QueryConfig struct{ HTTPAddr, BaseURL string }
type MediaConfig struct {
	App, RTMPServerURL, WHEPBaseURL, HLSBaseURL string
	RecordingBaseURL, RecordingArchiveBaseURL   string
	CallbackToken                               string
	RecordingArchiveEnabled                     bool
}
type MySQLConfig struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}
type DatabaseConfig struct {
	IdentityDSN    string
	RoomDSN        string
	CommerceDSN    string
	ArchiveDSN     string
	QueryDSN       string
	QueryWriterDSN string
}
type RedisConfig struct {
	URL            string
	Addr, Password string
	DB             int
}
type CentrifugoConfig struct {
	APIURL               string
	APIKey               string
	TokenSecret          string
	TokenTTL             time.Duration
	SubscriptionTokenTTL time.Duration
}
type AuthConfig struct {
	JWTSecret       string
	TokenTTL        time.Duration
	FluxFeedBaseURL string
	InternalToken   string
}
type DanmakuConfig struct {
	SensitiveWords []string
	UserRateLimit  int
	UserRateWindow time.Duration
}
type GiftConfig struct {
	MaxCountPerRequest int64
	UserRateLimit      int
	UserRateWindow     time.Duration
}
type LikeConfig struct {
	UserRateLimit  int64
	UserRateWindow time.Duration
	RoomCacheTTL   time.Duration
	BanCacheTTL    time.Duration
}
type WalletConfig struct{ DevCreditEnabled bool }
type KafkaConfig struct {
	Brokers                       []string
	DanmakuTopic                  string
	GiftTopic                     string
	StatsTopic                    string
	IdentityTopic                 string
	VideoIntegrationTopic         string
	RoomIntegrationTopic          string
	IdentityDomainTopic           string
	RoomDomainTopic               string
	GovernanceTopic               string
	DanmakuConsumerGroup          string
	GiftConsumerGroup             string
	IdentityConsumerGroup         string
	VideoIntegrationConsumerGroup string
	InteractionProjectionGroup    string
	CommerceProjectionGroup       string
	PresenceProjectionGroup       string
	RoomProjectionGroup           string
	QueryProjectionGroup          string
	ConsumerLease                 time.Duration
	ConsumerMaxRetries            int
	ConsumerRetryBackoff          time.Duration
	ConsumerRetryMaxBackoff       time.Duration
	ConsumerMaxReadyLag           int64
	TLSEnabled                    bool
	SASLMechanism                 string
	SASLUsername                  string
	SASLPassword                  string
}

type WorkerConfig struct {
	Roles []string
}
type ProjectionConfig struct {
	InteractionMode string
	CommerceMode    string
	PresenceMode    string
	RoomMode        string
	MaxStaleness    time.Duration
}
type TrafficConfig struct {
	HotViewers         int64
	ProtectViewers     int64
	HotDanmakuRate     int64
	ProtectDanmakuRate int64
	HotSampleRate      float64
	ProtectSampleRate  float64
	RateWindow         time.Duration
	AdaptiveEnabled    bool
	TargetFanoutRate   float64
	HotFanoutRate      float64
	ProtectFanoutRate  float64
	MinSampleRate      float64
}

type ObservabilityConfig struct {
	WorkerMetricsAddr string
	OTelEnabled       bool
	OTelEndpoint      string
	OTelInsecure      bool
	OTelSampleRatio   float64
	Environment       string
}

type OutboxConfig struct {
	PollInterval   time.Duration
	BatchSize      int
	Lease          time.Duration
	ProduceTimeout time.Duration
}

type EngagementConfig struct {
	ViewerTTL            time.Duration
	StatsInterval        time.Duration
	ActiveRoomWindow     time.Duration
	ActiveRoomBatch      int64
	ActiveRoomShards     int64
	LikeSnapshotInterval time.Duration
}

func LoadGateway() (GatewayConfig, error) {
	observability, err := loadObservability()
	if err != nil {
		return GatewayConfig{}, err
	}
	tokenTTL, err := time.ParseDuration(env("AUTH_TOKEN_TTL", "24h"))
	if err != nil || tokenTTL <= 0 {
		return GatewayConfig{}, fmt.Errorf("AUTH_TOKEN_TTL must be a positive duration")
	}
	identityRoomURL := env("IDENTITY_ROOM_BASE_URL", "http://localhost:8083")
	return GatewayConfig{
		HTTP:          HTTPConfig{Addr: env("HTTP_ADDR", ":8080")},
		Commerce:      CommerceConfig{BaseURL: env("COMMERCE_BASE_URL", "http://localhost:8081")},
		Interaction:   InteractionConfig{BaseURL: env("INTERACTION_BASE_URL", "http://localhost:8082")},
		Presence:      PresenceConfig{BaseURL: env("PRESENCE_BASE_URL", "http://localhost:8088")},
		Identity:      IdentityConfig{BaseURL: env("IDENTITY_BASE_URL", identityRoomURL)},
		Room:          RoomConfig{BaseURL: env("ROOM_BASE_URL", identityRoomURL)},
		IdentityRoom:  IdentityRoomConfig{BaseURL: identityRoomURL},
		Query:         QueryConfig{BaseURL: env("QUERY_BASE_URL", "http://localhost:8084")},
		Auth:          AuthConfig{JWTSecret: env("AUTH_JWT_SECRET", "dev-app-jwt-secret-change-me"), TokenTTL: tokenTTL, FluxFeedBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("FLUXFEED_BASE_URL")), "/"), InternalToken: strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN"))},
		Observability: observability,
	}, nil
}

func loadObservability() (ObservabilityConfig, error) {
	otelEnabled, err := strconv.ParseBool(env("OTEL_ENABLED", "true"))
	if err != nil {
		return ObservabilityConfig{}, fmt.Errorf("OTEL_ENABLED: %w", err)
	}
	otelInsecure, err := strconv.ParseBool(env("OTEL_INSECURE", "true"))
	if err != nil {
		return ObservabilityConfig{}, fmt.Errorf("OTEL_INSECURE: %w", err)
	}
	otelSampleRatio, err := strconv.ParseFloat(env("OTEL_SAMPLE_RATIO", "1"), 64)
	if err != nil || otelSampleRatio < 0 || otelSampleRatio > 1 {
		return ObservabilityConfig{}, fmt.Errorf("OTEL_SAMPLE_RATIO must be between 0 and 1")
	}
	return ObservabilityConfig{
		WorkerMetricsAddr: env("WORKER_METRICS_ADDR", ":9090"),
		OTelEnabled:       otelEnabled,
		OTelEndpoint:      env("OTEL_EXPORTER_OTLP_ENDPOINT", "otel-collector:4317"),
		OTelInsecure:      otelInsecure,
		OTelSampleRatio:   otelSampleRatio,
		Environment:       env("DEPLOYMENT_ENVIRONMENT", "development"),
	}, nil
}

func Load() (Config, error) {
	mysqlMaxOpenConns, err := strconv.Atoi(env("MYSQL_MAX_OPEN_CONNS", "40"))
	if err != nil || mysqlMaxOpenConns <= 0 {
		return Config{}, fmt.Errorf("MYSQL_MAX_OPEN_CONNS must be a positive integer")
	}
	mysqlMaxIdleConns, err := strconv.Atoi(env("MYSQL_MAX_IDLE_CONNS", "20"))
	if err != nil || mysqlMaxIdleConns < 0 || mysqlMaxIdleConns > mysqlMaxOpenConns {
		return Config{}, fmt.Errorf("MYSQL_MAX_IDLE_CONNS must be between 0 and MYSQL_MAX_OPEN_CONNS")
	}
	mysqlConnMaxLifetime, err := time.ParseDuration(env("MYSQL_CONN_MAX_LIFETIME", "30m"))
	if err != nil || mysqlConnMaxLifetime <= 0 {
		return Config{}, fmt.Errorf("MYSQL_CONN_MAX_LIFETIME must be a positive duration")
	}

	db, err := strconv.Atoi(env("REDIS_DB", "0"))
	if err != nil {
		return Config{}, fmt.Errorf("REDIS_DB: %w", err)
	}
	cfTTL, err := time.ParseDuration(env("CENTRIFUGO_TOKEN_TTL", "1h"))
	if err != nil {
		return Config{}, fmt.Errorf("CENTRIFUGO_TOKEN_TTL: %w", err)
	}
	subTTL, err := time.ParseDuration(env("CENTRIFUGO_SUBSCRIPTION_TOKEN_TTL", "5m"))
	if err != nil {
		return Config{}, fmt.Errorf("CENTRIFUGO_SUBSCRIPTION_TOKEN_TTL: %w", err)
	}
	authTTL, err := time.ParseDuration(env("AUTH_TOKEN_TTL", "24h"))
	if err != nil {
		return Config{}, fmt.Errorf("AUTH_TOKEN_TTL: %w", err)
	}

	viewerTTL, err := time.ParseDuration(env("VIEWER_TTL", "90s"))
	if err != nil || viewerTTL <= 0 {
		return Config{}, fmt.Errorf("VIEWER_TTL must be a positive duration")
	}
	statsInterval, err := time.ParseDuration(env("STATS_INTERVAL", "200ms"))
	if err != nil || statsInterval <= 0 {
		return Config{}, fmt.Errorf("STATS_INTERVAL must be a positive duration")
	}
	activeRoomWindow, err := time.ParseDuration(env("ACTIVE_ROOM_WINDOW", "3m"))
	if err != nil || activeRoomWindow <= viewerTTL {
		return Config{}, fmt.Errorf("ACTIVE_ROOM_WINDOW must be greater than VIEWER_TTL")
	}
	activeRoomBatch, err := strconv.ParseInt(env("ACTIVE_ROOM_BATCH", "1000"), 10, 64)
	if err != nil || activeRoomBatch <= 0 {
		return Config{}, fmt.Errorf("ACTIVE_ROOM_BATCH must be a positive integer")
	}
	activeRoomShards, err := strconv.ParseInt(env("ACTIVE_ROOM_SHARDS", "16"), 10, 64)
	if err != nil || activeRoomShards <= 0 || activeRoomShards > 1024 {
		return Config{}, fmt.Errorf("ACTIVE_ROOM_SHARDS must be between 1 and 1024")
	}
	likeSnapshotInterval, err := time.ParseDuration(env("LIKE_SNAPSHOT_INTERVAL", "10s"))
	if err != nil || likeSnapshotInterval <= 0 {
		return Config{}, fmt.Errorf("LIKE_SNAPSHOT_INTERVAL must be a positive duration")
	}
	likeUserRateLimit, err := strconv.ParseInt(env("LIKE_USER_RATE_LIMIT", "300"), 10, 64)
	if err != nil || likeUserRateLimit <= 0 {
		return Config{}, fmt.Errorf("LIKE_USER_RATE_LIMIT must be a positive integer")
	}
	likeUserRateWindow, err := time.ParseDuration(env("LIKE_USER_RATE_WINDOW", "1s"))
	if err != nil || likeUserRateWindow <= 0 {
		return Config{}, fmt.Errorf("LIKE_USER_RATE_WINDOW must be a positive duration")
	}
	likeRoomCacheTTL, err := time.ParseDuration(env("LIKE_ROOM_CACHE_TTL", "2s"))
	if err != nil || likeRoomCacheTTL <= 0 {
		return Config{}, fmt.Errorf("LIKE_ROOM_CACHE_TTL must be a positive duration")
	}
	likeBanCacheTTL, err := time.ParseDuration(env("LIKE_BAN_CACHE_TTL", "1s"))
	if err != nil || likeBanCacheTTL <= 0 {
		return Config{}, fmt.Errorf("LIKE_BAN_CACHE_TTL must be a positive duration")
	}
	devCreditEnabled, err := strconv.ParseBool(env("ENABLE_DEV_WALLET_CREDIT", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("ENABLE_DEV_WALLET_CREDIT: %w", err)
	}

	danmakuUserRateLimit, err := strconv.Atoi(env("DANMAKU_USER_RATE_LIMIT", "5"))
	if err != nil || danmakuUserRateLimit <= 0 {
		return Config{}, fmt.Errorf("DANMAKU_USER_RATE_LIMIT must be a positive integer")
	}
	danmakuUserRateWindow, err := time.ParseDuration(env("DANMAKU_USER_RATE_WINDOW", "10s"))
	if err != nil || danmakuUserRateWindow <= 0 {
		return Config{}, fmt.Errorf("DANMAKU_USER_RATE_WINDOW must be a positive duration")
	}
	giftMaxCount, err := strconv.ParseInt(env("GIFT_MAX_COUNT_PER_REQUEST", "100"), 10, 64)
	if err != nil || giftMaxCount <= 0 || giftMaxCount > 10000 {
		return Config{}, fmt.Errorf("GIFT_MAX_COUNT_PER_REQUEST must be between 1 and 10000")
	}
	giftUserRateLimit, err := strconv.Atoi(env("GIFT_USER_RATE_LIMIT", "10"))
	if err != nil || giftUserRateLimit <= 0 {
		return Config{}, fmt.Errorf("GIFT_USER_RATE_LIMIT must be a positive integer")
	}
	giftUserRateWindow, err := time.ParseDuration(env("GIFT_USER_RATE_WINDOW", "1s"))
	if err != nil || giftUserRateWindow <= 0 {
		return Config{}, fmt.Errorf("GIFT_USER_RATE_WINDOW must be a positive duration")
	}
	projectionMaxStaleness, err := time.ParseDuration(env("PROJECTION_MAX_STALENESS", "5m"))
	if err != nil || projectionMaxStaleness <= 0 {
		return Config{}, fmt.Errorf("PROJECTION_MAX_STALENESS must be a positive duration")
	}
	projectionMode, err := loadProjectionMode("PROJECTION_MODE", "shadow")
	if err != nil {
		return Config{}, err
	}
	interactionProjectionMode, err := loadProjectionMode("INTERACTION_PROJECTION_MODE", projectionMode)
	if err != nil {
		return Config{}, err
	}
	commerceProjectionMode, err := loadProjectionMode("COMMERCE_PROJECTION_MODE", projectionMode)
	if err != nil {
		return Config{}, err
	}
	presenceProjectionMode, err := loadProjectionMode("PRESENCE_PROJECTION_MODE", "prefer")
	if err != nil {
		return Config{}, err
	}
	roomProjectionMode, err := loadProjectionMode("ROOM_PROJECTION_MODE", "prefer")
	if err != nil {
		return Config{}, err
	}

	workerRoles := splitCSV(env("WORKER_ROLES", "stats,like-snapshot,outbox,identity-outbox,room-outbox,gift-consumer,danmaku-consumer,identity-projection,video-projection,interaction-projection,commerce-projection,presence-access-projection,room-identity-projection,query-message-projection"))
	if len(workerRoles) == 0 {
		return Config{}, fmt.Errorf("WORKER_ROLES must contain at least one role")
	}
	allowedWorkerRoles := map[string]struct{}{
		"stats": {}, "like-snapshot": {}, "outbox": {}, "identity-outbox": {}, "room-outbox": {}, "gift-consumer": {}, "danmaku-consumer": {}, "identity-projection": {}, "video-projection": {}, "interaction-projection": {}, "commerce-projection": {}, "presence-access-projection": {}, "room-identity-projection": {}, "query-message-projection": {},
	}
	seenWorkerRoles := make(map[string]struct{}, len(workerRoles))
	for i, role := range workerRoles {
		role = strings.ToLower(strings.TrimSpace(role))
		if _, ok := allowedWorkerRoles[role]; !ok {
			return Config{}, fmt.Errorf("WORKER_ROLES contains unsupported role %q", role)
		}
		if _, duplicate := seenWorkerRoles[role]; duplicate {
			return Config{}, fmt.Errorf("WORKER_ROLES contains duplicate role %q", role)
		}
		workerRoles[i] = role
		seenWorkerRoles[role] = struct{}{}
	}

	kafkaBrokers := splitCSV(env("KAFKA_BROKERS", "kafka:9092"))
	if len(kafkaBrokers) == 0 {
		return Config{}, fmt.Errorf("KAFKA_BROKERS must contain at least one broker")
	}
	kafkaTLSEnabled, err := strconv.ParseBool(env("KAFKA_TLS_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("KAFKA_TLS_ENABLED: %w", err)
	}
	kafkaSASLMechanism := strings.ToLower(strings.TrimSpace(os.Getenv("KAFKA_SASL_MECHANISM")))
	switch kafkaSASLMechanism {
	case "", "plain", "scram-sha-256", "scram-sha-512":
	default:
		return Config{}, fmt.Errorf("KAFKA_SASL_MECHANISM must be one of: plain, scram-sha-256, scram-sha-512")
	}
	needsKafkaCredentials := true // live-api uses Kafka for best-effort danmaku persistence.
	if rawRoles := strings.TrimSpace(os.Getenv("WORKER_ROLES")); rawRoles != "" {
		needsKafkaCredentials = false
		for _, role := range workerRoles {
			if role == "stats" || role == "outbox" || role == "identity-outbox" || role == "room-outbox" || role == "gift-consumer" || role == "danmaku-consumer" || role == "identity-projection" || role == "video-projection" || role == "interaction-projection" || role == "commerce-projection" || role == "presence-access-projection" || role == "room-identity-projection" || role == "query-message-projection" {
				needsKafkaCredentials = true
				break
			}
		}
	}
	if kafkaSASLMechanism != "" && needsKafkaCredentials && (os.Getenv("KAFKA_SASL_USERNAME") == "" || os.Getenv("KAFKA_SASL_PASSWORD") == "") {
		return Config{}, fmt.Errorf("KAFKA_SASL_USERNAME and KAFKA_SASL_PASSWORD are required when Kafka is used with KAFKA_SASL_MECHANISM")
	}
	consumerLease, err := time.ParseDuration(env("KAFKA_CONSUMER_LEASE", "30s"))
	if err != nil || consumerLease <= 0 {
		return Config{}, fmt.Errorf("KAFKA_CONSUMER_LEASE must be a positive duration")
	}
	consumerMaxRetries, err := strconv.Atoi(env("KAFKA_CONSUMER_MAX_RETRIES", "6"))
	if err != nil || consumerMaxRetries < 1 || consumerMaxRetries > 10 {
		return Config{}, fmt.Errorf("KAFKA_CONSUMER_MAX_RETRIES must be between 1 and 10")
	}
	consumerRetryBackoff, err := time.ParseDuration(env("KAFKA_CONSUMER_RETRY_BACKOFF", "1s"))
	if err != nil || consumerRetryBackoff <= 0 || consumerRetryBackoff > 10*time.Second {
		return Config{}, fmt.Errorf("KAFKA_CONSUMER_RETRY_BACKOFF must be between 1ns and 10s")
	}
	consumerRetryMaxBackoff, err := time.ParseDuration(env("KAFKA_CONSUMER_RETRY_MAX_BACKOFF", "10s"))
	if err != nil || consumerRetryMaxBackoff < consumerRetryBackoff || consumerRetryMaxBackoff > 10*time.Second {
		return Config{}, fmt.Errorf("KAFKA_CONSUMER_RETRY_MAX_BACKOFF must be between KAFKA_CONSUMER_RETRY_BACKOFF and 10s")
	}
	consumerMaxReadyLag, err := strconv.ParseInt(env("KAFKA_CONSUMER_MAX_READY_LAG", "1000"), 10, 64)
	if err != nil || consumerMaxReadyLag < 0 || consumerMaxReadyLag > 1_000_000_000 {
		return Config{}, fmt.Errorf("KAFKA_CONSUMER_MAX_READY_LAG must be between 0 and 1000000000")
	}
	outboxPoll, err := time.ParseDuration(env("OUTBOX_POLL_INTERVAL", "100ms"))
	if err != nil || outboxPoll <= 0 {
		return Config{}, fmt.Errorf("OUTBOX_POLL_INTERVAL must be a positive duration")
	}
	outboxBatch, err := strconv.Atoi(env("OUTBOX_BATCH_SIZE", "100"))
	if err != nil || outboxBatch <= 0 || outboxBatch > 1000 {
		return Config{}, fmt.Errorf("OUTBOX_BATCH_SIZE must be between 1 and 1000")
	}
	outboxLease, err := time.ParseDuration(env("OUTBOX_LEASE", "30s"))
	if err != nil || outboxLease <= 0 {
		return Config{}, fmt.Errorf("OUTBOX_LEASE must be a positive duration")
	}
	outboxProduceTimeout, err := time.ParseDuration(env("OUTBOX_PRODUCE_TIMEOUT", "5s"))
	if err != nil || outboxProduceTimeout <= 0 {
		return Config{}, fmt.Errorf("OUTBOX_PRODUCE_TIMEOUT must be a positive duration")
	}

	observability, err := loadObservability()
	if err != nil {
		return Config{}, err
	}

	hotViewers, err := strconv.ParseInt(env("DANMAKU_HOT_VIEWERS", "50000"), 10, 64)
	if err != nil || hotViewers <= 0 {
		return Config{}, fmt.Errorf("DANMAKU_HOT_VIEWERS must be a positive integer")
	}
	protectViewers, err := strconv.ParseInt(env("DANMAKU_PROTECT_VIEWERS", "100000"), 10, 64)
	if err != nil || protectViewers < hotViewers {
		return Config{}, fmt.Errorf("DANMAKU_PROTECT_VIEWERS must be >= DANMAKU_HOT_VIEWERS")
	}
	hotRate, err := strconv.ParseInt(env("DANMAKU_HOT_RATE", "500"), 10, 64)
	if err != nil || hotRate <= 0 {
		return Config{}, fmt.Errorf("DANMAKU_HOT_RATE must be a positive integer")
	}
	protectRate, err := strconv.ParseInt(env("DANMAKU_PROTECT_RATE", "2000"), 10, 64)
	if err != nil || protectRate < hotRate {
		return Config{}, fmt.Errorf("DANMAKU_PROTECT_RATE must be >= DANMAKU_HOT_RATE")
	}
	hotSample, err := strconv.ParseFloat(env("DANMAKU_HOT_SAMPLE_RATE", "0.5"), 64)
	if err != nil || hotSample <= 0 || hotSample > 1 {
		return Config{}, fmt.Errorf("DANMAKU_HOT_SAMPLE_RATE must be in (0,1]")
	}
	protectSample, err := strconv.ParseFloat(env("DANMAKU_PROTECT_SAMPLE_RATE", "0.2"), 64)
	if err != nil || protectSample <= 0 || protectSample > hotSample {
		return Config{}, fmt.Errorf("DANMAKU_PROTECT_SAMPLE_RATE must be in (0,DANMAKU_HOT_SAMPLE_RATE]")
	}
	rateWindow, err := time.ParseDuration(env("DANMAKU_RATE_WINDOW", "1s"))
	if err != nil || rateWindow < time.Millisecond {
		return Config{}, fmt.Errorf("DANMAKU_RATE_WINDOW must be at least 1ms")
	}
	adaptiveEnabled, err := strconv.ParseBool(env("DANMAKU_ADAPTIVE_ENABLED", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("DANMAKU_ADAPTIVE_ENABLED: %w", err)
	}
	targetFanout, err := strconv.ParseFloat(env("DANMAKU_TARGET_FANOUT_RATE", "25000"), 64)
	if err != nil || targetFanout <= 0 {
		return Config{}, fmt.Errorf("DANMAKU_TARGET_FANOUT_RATE must be positive")
	}
	hotFanout, err := strconv.ParseFloat(env("DANMAKU_HOT_FANOUT_RATE", "30000"), 64)
	if err != nil || hotFanout < targetFanout {
		return Config{}, fmt.Errorf("DANMAKU_HOT_FANOUT_RATE must be >= DANMAKU_TARGET_FANOUT_RATE")
	}
	protectFanout, err := strconv.ParseFloat(env("DANMAKU_PROTECT_FANOUT_RATE", "40000"), 64)
	if err != nil || protectFanout < hotFanout {
		return Config{}, fmt.Errorf("DANMAKU_PROTECT_FANOUT_RATE must be >= DANMAKU_HOT_FANOUT_RATE")
	}
	minSampleRate, err := strconv.ParseFloat(env("DANMAKU_MIN_SAMPLE_RATE", "0.05"), 64)
	if err != nil || minSampleRate <= 0 || minSampleRate > 1 {
		return Config{}, fmt.Errorf("DANMAKU_MIN_SAMPLE_RATE must be in (0,1]")
	}
	recordingArchiveEnabled, err := strconv.ParseBool(env("MEDIA_RECORDING_ARCHIVE_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("MEDIA_RECORDING_ARCHIVE_ENABLED: %w", err)
	}
	recordingArchiveBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MEDIA_RECORDING_ARCHIVE_BASE_URL")), "/")
	if recordingArchiveEnabled && recordingArchiveBaseURL == "" {
		return Config{}, fmt.Errorf("MEDIA_RECORDING_ARCHIVE_BASE_URL is required when recording archive is enabled")
	}

	var words []string
	for _, w := range strings.Split(env("DANMAKU_SENSITIVE_WORDS", "spam,banned"), ",") {
		if w = strings.TrimSpace(w); w != "" {
			words = append(words, w)
		}
	}
	return Config{
		HTTP:         HTTPConfig{Addr: env("HTTP_ADDR", ":8080")},
		Commerce:     CommerceConfig{HTTPAddr: env("COMMERCE_HTTP_ADDR", ":8081"), BaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("COMMERCE_BASE_URL")), "/")},
		Interaction:  InteractionConfig{HTTPAddr: env("INTERACTION_HTTP_ADDR", ":8082"), BaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("INTERACTION_BASE_URL")), "/")},
		Presence:     PresenceConfig{HTTPAddr: env("PRESENCE_HTTP_ADDR", ":8088"), BaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("PRESENCE_BASE_URL")), "/")},
		Identity:     IdentityConfig{HTTPAddr: env("IDENTITY_HTTP_ADDR", ":8086"), BaseURL: strings.TrimRight(env("IDENTITY_BASE_URL", "http://localhost:8086"), "/")},
		Room:         RoomConfig{HTTPAddr: env("ROOM_HTTP_ADDR", ":8087"), BaseURL: strings.TrimRight(env("ROOM_BASE_URL", "http://localhost:8087"), "/")},
		IdentityRoom: IdentityRoomConfig{HTTPAddr: env("IDENTITY_ROOM_HTTP_ADDR", ":8083"), BaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("IDENTITY_ROOM_BASE_URL")), "/")},
		Query:        QueryConfig{HTTPAddr: env("QUERY_HTTP_ADDR", ":8084"), BaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("QUERY_BASE_URL")), "/")},
		MySQL: MySQLConfig{
			MaxOpenConns:    mysqlMaxOpenConns,
			MaxIdleConns:    mysqlMaxIdleConns,
			ConnMaxLifetime: mysqlConnMaxLifetime,
		},
		Databases: DatabaseConfig{
			IdentityDSN:    env("IDENTITY_MYSQL_DSN", "live_identity_app:identity-app@tcp(mysql:3306)/identity?parseTime=true&charset=utf8mb4"),
			RoomDSN:        env("ROOM_MYSQL_DSN", "live_room_app:room-app@tcp(mysql:3306)/room?parseTime=true&charset=utf8mb4"),
			CommerceDSN:    env("COMMERCE_MYSQL_DSN", "live_commerce_app:commerce-app@tcp(mysql:3306)/commerce?parseTime=true&charset=utf8mb4"),
			ArchiveDSN:     env("ARCHIVE_MYSQL_DSN", "live_archive_app:archive-app@tcp(mysql:3306)/archive?parseTime=true&charset=utf8mb4"),
			QueryDSN:       env("QUERY_MYSQL_DSN", "live_query_audit:query-audit@tcp(mysql:3306)/query?parseTime=true&charset=utf8mb4"),
			QueryWriterDSN: env("QUERY_WRITER_MYSQL_DSN", "live_query_app:query-app@tcp(mysql:3306)/query?parseTime=true&charset=utf8mb4"),
		},
		Redis: RedisConfig{URL: os.Getenv("REDIS_URL"), Addr: env("REDIS_ADDR", "redis:6379"), Password: os.Getenv("REDIS_PASSWORD"), DB: db},
		Centrifugo: CentrifugoConfig{
			APIURL:               env("CENTRIFUGO_API_URL", "http://centrifugo:8000/api"),
			APIKey:               env("CENTRIFUGO_API_KEY", "dev-api-key-change-me"),
			TokenSecret:          env("CENTRIFUGO_TOKEN_SECRET", "dev-token-secret-change-me"),
			TokenTTL:             cfTTL,
			SubscriptionTokenTTL: subTTL,
		},
		Auth:       AuthConfig{JWTSecret: env("AUTH_JWT_SECRET", "dev-app-jwt-secret-change-me"), TokenTTL: authTTL, FluxFeedBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("FLUXFEED_BASE_URL")), "/"), InternalToken: strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN"))},
		Danmaku:    DanmakuConfig{SensitiveWords: words, UserRateLimit: danmakuUserRateLimit, UserRateWindow: danmakuUserRateWindow},
		Like:       LikeConfig{UserRateLimit: likeUserRateLimit, UserRateWindow: likeUserRateWindow, RoomCacheTTL: likeRoomCacheTTL, BanCacheTTL: likeBanCacheTTL},
		Gift:       GiftConfig{MaxCountPerRequest: giftMaxCount, UserRateLimit: giftUserRateLimit, UserRateWindow: giftUserRateWindow},
		Engagement: EngagementConfig{ViewerTTL: viewerTTL, StatsInterval: statsInterval, ActiveRoomWindow: activeRoomWindow, ActiveRoomBatch: activeRoomBatch, ActiveRoomShards: activeRoomShards, LikeSnapshotInterval: likeSnapshotInterval},
		Wallet:     WalletConfig{DevCreditEnabled: devCreditEnabled},
		Kafka: KafkaConfig{
			Brokers:                       kafkaBrokers,
			DanmakuTopic:                  env("KAFKA_DANMAKU_TOPIC", "live.danmaku.v1"),
			GiftTopic:                     env("KAFKA_GIFT_TOPIC", "live.gift.v1"),
			StatsTopic:                    env("KAFKA_STATS_TOPIC", "live.stats.v1"),
			IdentityTopic:                 env("KAFKA_IDENTITY_TOPIC", "integration.identity.v1"),
			VideoIntegrationTopic:         env("KAFKA_VIDEO_INTEGRATION_TOPIC", "integration.video.v1"),
			RoomIntegrationTopic:          env("KAFKA_ROOM_INTEGRATION_TOPIC", "integration.room.v1"),
			IdentityDomainTopic:           env("KAFKA_IDENTITY_DOMAIN_TOPIC", "live.identity.v1"),
			RoomDomainTopic:               env("KAFKA_ROOM_DOMAIN_TOPIC", "live.room.v1"),
			GovernanceTopic:               env("KAFKA_GOVERNANCE_TOPIC", "live.governance.v1"),
			DanmakuConsumerGroup:          env("KAFKA_DANMAKU_CONSUMER_GROUP", "live-danmaku-persist-v1"),
			GiftConsumerGroup:             env("KAFKA_GIFT_CONSUMER_GROUP", "live-gift-realtime-v1"),
			IdentityConsumerGroup:         env("KAFKA_IDENTITY_CONSUMER_GROUP", "lumi-identity-projection-v1"),
			VideoIntegrationConsumerGroup: env("KAFKA_VIDEO_INTEGRATION_CONSUMER_GROUP", "lumi-video-projection-v1"),
			InteractionProjectionGroup:    env("KAFKA_INTERACTION_PROJECTION_GROUP", "live-interaction-access-v1"),
			CommerceProjectionGroup:       env("KAFKA_COMMERCE_PROJECTION_GROUP", "live-commerce-access-v1"),
			PresenceProjectionGroup:       env("KAFKA_PRESENCE_PROJECTION_GROUP", "live-presence-access-v1"),
			RoomProjectionGroup:           env("KAFKA_ROOM_IDENTITY_PROJECTION_GROUP", "live-room-identity-v1"),
			QueryProjectionGroup:          env("KAFKA_QUERY_MESSAGE_PROJECTION_GROUP", "live-query-message-v1"),
			ConsumerLease:                 consumerLease,
			ConsumerMaxRetries:            consumerMaxRetries,
			ConsumerRetryBackoff:          consumerRetryBackoff,
			ConsumerRetryMaxBackoff:       consumerRetryMaxBackoff,
			ConsumerMaxReadyLag:           consumerMaxReadyLag,
			TLSEnabled:                    kafkaTLSEnabled,
			SASLMechanism:                 kafkaSASLMechanism,
			SASLUsername:                  os.Getenv("KAFKA_SASL_USERNAME"),
			SASLPassword:                  os.Getenv("KAFKA_SASL_PASSWORD"),
		},
		Outbox:     OutboxConfig{PollInterval: outboxPoll, BatchSize: outboxBatch, Lease: outboxLease, ProduceTimeout: outboxProduceTimeout},
		Traffic:    TrafficConfig{HotViewers: hotViewers, ProtectViewers: protectViewers, HotDanmakuRate: hotRate, ProtectDanmakuRate: protectRate, HotSampleRate: hotSample, ProtectSampleRate: protectSample, RateWindow: rateWindow, AdaptiveEnabled: adaptiveEnabled, TargetFanoutRate: targetFanout, HotFanoutRate: hotFanout, ProtectFanoutRate: protectFanout, MinSampleRate: minSampleRate},
		Worker:     WorkerConfig{Roles: workerRoles},
		Projection: ProjectionConfig{InteractionMode: interactionProjectionMode, CommerceMode: commerceProjectionMode, PresenceMode: presenceProjectionMode, RoomMode: roomProjectionMode, MaxStaleness: projectionMaxStaleness},
		Media: MediaConfig{
			App:                     env("MEDIA_APP", "live"),
			RTMPServerURL:           strings.TrimRight(env("MEDIA_RTMP_SERVER_URL", "rtmp://localhost:1935/live"), "/"),
			WHEPBaseURL:             env("MEDIA_WHEP_BASE_URL", "http://localhost:1985/rtc/v1/whep/"),
			HLSBaseURL:              env("MEDIA_HLS_BASE_URL", "http://localhost:8085/streams/abr"),
			RecordingBaseURL:        env("MEDIA_RECORDING_BASE_URL", "http://localhost:8085/recordings"),
			RecordingArchiveBaseURL: recordingArchiveBaseURL,
			RecordingArchiveEnabled: recordingArchiveEnabled,
			CallbackToken:           env("MEDIA_CALLBACK_TOKEN", "dev-media-callback-token-change-me"),
		},
		Observability: observability,
	}, nil
}

func splitCSV(raw string) []string {
	var out []string
	for _, v := range strings.Split(raw, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func loadProjectionMode(key, fallback string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(env(key, fallback)))
	if mode != "shadow" && mode != "prefer" {
		return "", fmt.Errorf("%s must be one of: shadow, prefer", key)
	}
	return mode, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
