package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/example/live-platform/internal/accessprojection"
	"github.com/example/live-platform/internal/config"
	"github.com/example/live-platform/internal/danmaku"
	"github.com/example/live-platform/internal/eventdedup"
	"github.com/example/live-platform/internal/gift"
	"github.com/example/live-platform/internal/identityclient"
	"github.com/example/live-platform/internal/identityprojection"
	"github.com/example/live-platform/internal/idgen"
	"github.com/example/live-platform/internal/like"
	"github.com/example/live-platform/internal/mq"
	"github.com/example/live-platform/internal/observability"
	"github.com/example/live-platform/internal/outbox"
	"github.com/example/live-platform/internal/queryprojection"
	"github.com/example/live-platform/internal/realtime"
	"github.com/example/live-platform/internal/stats"
	"github.com/example/live-platform/internal/store/mysqlstore"
	"github.com/example/live-platform/internal/store/redisstore"
	"github.com/example/live-platform/internal/videoprojection"
)

func main() {
	baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	log := slog.New(observability.NewTraceHandler(baseHandler))
	cfg, err := config.Load()
	if err != nil {
		log.Error("load config", "error", err)
		os.Exit(1)
	}
	roles := roleSet(cfg.Worker.Roles)

	traceShutdown, err := observability.InitTracer(context.Background(), observability.TraceConfig{
		Enabled: cfg.Observability.OTelEnabled, ServiceName: "live-worker", Environment: cfg.Observability.Environment,
		Endpoint: cfg.Observability.OTelEndpoint, Insecure: cfg.Observability.OTelInsecure, SampleRatio: cfg.Observability.OTelSampleRatio,
	})
	if err != nil {
		log.Error("init tracing", "error", err)
		os.Exit(1)
	}
	defer shutdownTracing(log, traceShutdown)
	metrics := observability.NewMetrics("live-worker")
	readiness := newWorkerReadiness(cfg.Kafka.ConsumerMaxReadyLag)

	needsRedis := roles["stats"] || roles["like-snapshot"] || roles["gift-consumer"] || roles["interaction-projection"] || roles["commerce-projection"] || roles["presence-access-projection"] || roles["room-identity-projection"]
	needsPublisher := roles["stats"] || roles["gift-consumer"]

	pool := mysqlstore.Config{MaxOpenConns: cfg.MySQL.MaxOpenConns, MaxIdleConns: cfg.MySQL.MaxIdleConns, ConnMaxLifetime: cfg.MySQL.ConnMaxLifetime}
	openStore := func(name, dsn string) *mysqlstore.Store {
		store, openErr := mysqlstore.Open(dsn, pool)
		if openErr != nil {
			log.Error("open mysql", "database", name, "error", openErr)
			os.Exit(1)
		}
		metrics.RegisterDBPool(name, store.Stats)
		readiness.AddDependency(name, store)
		return store
	}
	var identityDB, commerceDB, roomDB, archiveDB, queryDB *mysqlstore.Store
	if roles["outbox"] {
		commerceDB = openStore("commerce-mysql", cfg.Databases.CommerceDSN)
		defer func() { _ = commerceDB.Close() }()
	}
	if roles["room-outbox"] {
		roomDB = openStore("room-mysql", cfg.Databases.RoomDSN)
		defer func() { _ = roomDB.Close() }()
	}
	if roles["identity-outbox"] {
		identityDB = openStore("identity-mysql", cfg.Databases.IdentityDSN)
		defer func() { _ = identityDB.Close() }()
	}
	if roles["gift-consumer"] || roles["danmaku-consumer"] || roles["identity-projection"] || roles["video-projection"] {
		archiveDB = openStore("archive-mysql", cfg.Databases.ArchiveDSN)
		defer func() { _ = archiveDB.Close() }()
	}
	if roles["like-snapshot"] || roles["video-projection"] || roles["query-message-projection"] {
		queryDB = openStore("query-mysql", cfg.Databases.QueryWriterDSN)
		defer func() { _ = queryDB.Close() }()
	}

	var redis *redisstore.Store
	if needsRedis {
		redis, err = redisstore.Open(redisstore.Config{URL: cfg.Redis.URL, Addr: cfg.Redis.Addr, Password: cfg.Redis.Password, DB: cfg.Redis.DB, ActiveRoomShards: cfg.Engagement.ActiveRoomShards})
		if err != nil {
			log.Error("open redis", "error", err)
			os.Exit(1)
		}
		defer func() {
			if closeErr := redis.Close(); closeErr != nil {
				log.Error("close redis", "error", closeErr)
			}
		}()
		readiness.AddDependency("redis", redis)
	}

	var publisher *realtime.Centrifugo
	if needsPublisher {
		publisher = realtime.NewCentrifugo(cfg.Centrifugo.APIURL, cfg.Centrifugo.APIKey, metrics)
		readiness.AddDependency("centrifugo", publisher)
	}

	kafkaCfg := mq.ClientConfig{
		Brokers: cfg.Kafka.Brokers, TLSEnabled: cfg.Kafka.TLSEnabled, SASLMechanism: cfg.Kafka.SASLMechanism,
		SASLUsername: cfg.Kafka.SASLUsername, SASLPassword: cfg.Kafka.SASLPassword,
		ConsumerMaxRetries: cfg.Kafka.ConsumerMaxRetries, ConsumerRetryBackoff: cfg.Kafka.ConsumerRetryBackoff,
		ConsumerRetryMaxBackoff: cfg.Kafka.ConsumerRetryMaxBackoff,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	componentErr := make(chan error, len(cfg.Worker.Roles))
	var wg sync.WaitGroup
	run := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Info("worker component started", "component", name)
			if err := fn(ctx); err != nil && !errors.Is(err, context.Canceled) {
				componentErr <- errors.New(name + ": " + err.Error())
			}
		}()
	}

	if roles["like-snapshot"] {
		checkpoints := like.NewMySQLCheckpointStore(queryDB)
		snapshotter := like.NewSnapshotter(log, redis, checkpoints, cfg.Engagement.LikeSnapshotInterval, cfg.Engagement.ActiveRoomWindow, cfg.Engagement.ActiveRoomBatch)
		run("like-snapshot", snapshotter.Run)
	}

	var kafkaProducer *mq.Producer
	if roles["stats"] || roles["outbox"] || roles["identity-outbox"] || roles["room-outbox"] || roles["gift-consumer"] || roles["danmaku-consumer"] || roles["identity-projection"] || roles["video-projection"] || roles["interaction-projection"] || roles["commerce-projection"] || roles["presence-access-projection"] || roles["room-identity-projection"] || roles["query-message-projection"] {
		kafkaProducer, err = mq.NewProducerWithConfig(kafkaCfg, log, metrics)
		if err != nil {
			log.Error("create kafka producer", "error", err)
			os.Exit(1)
		}
		defer kafkaProducer.Close()
		readiness.AddDependency("kafka", kafkaProducer)
		if roles["outbox"] {
			outboxRepo := outbox.NewRepository(commerceDB)
			outboxPublisher := outbox.NewPublisher(log, outboxRepo, kafkaProducer, "worker-"+idgen.New(), cfg.Outbox.PollInterval, cfg.Outbox.BatchSize, cfg.Outbox.Lease, cfg.Outbox.ProduceTimeout, metrics)
			run("outbox-publisher", outboxPublisher.Run)
		}
		if roles["identity-outbox"] {
			identityOutbox := outbox.NewRepository(identityDB)
			publisher := outbox.NewPublisher(log, identityOutbox, kafkaProducer, "identity-worker-"+idgen.New(), cfg.Outbox.PollInterval, cfg.Outbox.BatchSize, cfg.Outbox.Lease, cfg.Outbox.ProduceTimeout)
			run("identity-outbox-publisher", publisher.Run)
		}
		if roles["room-outbox"] {
			roomOutbox := outbox.NewRepository(roomDB)
			publisher := outbox.NewPublisher(log, roomOutbox, kafkaProducer, "room-worker-"+idgen.New(), cfg.Outbox.PollInterval, cfg.Outbox.BatchSize, cfg.Outbox.Lease, cfg.Outbox.ProduceTimeout)
			run("room-outbox-publisher", publisher.Run)
		}
	}
	dlqWriter := mq.NewKafkaDeadLetterWriter(kafkaProducer)
	if roles["stats"] {
		statsStore := stats.NewRedisStore(redis)
		aggregator := stats.NewAggregator(log, statsStore, publisher, cfg.Engagement.StatsInterval, cfg.Engagement.ActiveRoomWindow, cfg.Engagement.ActiveRoomBatch, metrics).
			WithProjectionPublisher(stats.NewKafkaPublisher(kafkaProducer, cfg.Kafka.StatsTopic))
		run("stats-aggregator", aggregator.Run)
	}

	var giftConsumer *mq.Consumer
	if roles["gift-consumer"] {
		giftConsumer, err = mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.GiftConsumerGroup, []string{cfg.Kafka.GiftTopic}, log, metrics)
		if err != nil {
			log.Error("create gift consumer", "error", err)
			os.Exit(1)
		}
		giftConsumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("gift-consumer", giftConsumer)
		defer giftConsumer.Close()
		dedup := eventdedup.NewStore(archiveDB)
		giftHandler := gift.NewConsumerHandler(cfg.Kafka.GiftConsumerGroup, dedup, publisher, cfg.Kafka.ConsumerLease, redisstore.NewPresenceStore(redis, cfg.Engagement.ViewerTTL))
		run("gift-consumer", func(ctx context.Context) error { return giftConsumer.Run(ctx, giftHandler) })
	}

	var danmakuConsumer *mq.Consumer
	if roles["danmaku-consumer"] {
		danmakuConsumer, err = mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.DanmakuConsumerGroup, []string{cfg.Kafka.DanmakuTopic}, log, metrics)
		if err != nil {
			log.Error("create danmaku consumer", "error", err)
			os.Exit(1)
		}
		danmakuConsumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("danmaku-consumer", danmakuConsumer)
		defer danmakuConsumer.Close()
		danmakuHandler := danmaku.NewPersistenceHandler(archiveDB, log)
		run("danmaku-consumer", func(ctx context.Context) error { return danmakuConsumer.Run(ctx, danmakuHandler) })
	}

	var identityConsumer *mq.Consumer
	if roles["identity-projection"] {
		identityConsumer, err = mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.IdentityConsumerGroup, []string{cfg.Kafka.IdentityTopic}, log, metrics)
		if err != nil {
			log.Error("create identity projection consumer", "error", err)
			os.Exit(1)
		}
		identityConsumer.WithDeadLetterWriter(dlqWriter)
		defer identityConsumer.Close()
		identityClient := identityclient.NewInternal(cfg.Identity.BaseURL, cfg.Auth.InternalToken)
		readiness.AddDependency("identity", identityClient)
		readiness.AddConsumer("identity-projection", identityConsumer)
		projectionHandler := identityprojection.NewHandler(cfg.Kafka.IdentityConsumerGroup, eventdedup.NewStore(archiveDB), identityClient, cfg.Kafka.ConsumerLease)
		run("identity-projection", func(ctx context.Context) error { return identityConsumer.Run(ctx, projectionHandler) })
	}
	if roles["video-projection"] {
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.VideoIntegrationConsumerGroup, []string{cfg.Kafka.VideoIntegrationTopic}, log, metrics)
		if consumerErr != nil {
			log.Error("create video projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("video-projection", consumer)
		defer consumer.Close()
		handler := videoprojection.NewHandler(cfg.Kafka.VideoIntegrationConsumerGroup, eventdedup.NewStore(archiveDB), queryDB, cfg.Kafka.ConsumerLease)
		run("video-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}
	projectionTopics := accessprojection.Topics{Identity: cfg.Kafka.IdentityDomainTopic, Room: cfg.Kafka.RoomDomainTopic, Governance: cfg.Kafka.GovernanceTopic}
	if roles["interaction-projection"] {
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.InteractionProjectionGroup, []string{projectionTopics.Identity, projectionTopics.Room, projectionTopics.Governance}, log, metrics)
		if consumerErr != nil {
			log.Error("create interaction projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("interaction-projection", consumer)
		defer consumer.Close()
		handler := accessprojection.NewHandler(accessprojection.NamespaceInteraction, redis, projectionTopics, metrics)
		run("interaction-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}
	if roles["commerce-projection"] {
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.CommerceProjectionGroup, []string{projectionTopics.Identity, projectionTopics.Room, projectionTopics.Governance}, log, metrics)
		if consumerErr != nil {
			log.Error("create commerce projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("commerce-projection", consumer)
		defer consumer.Close()
		handler := accessprojection.NewHandler(accessprojection.NamespaceCommerce, redis, projectionTopics, metrics)
		run("commerce-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}
	if roles["presence-access-projection"] {
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.PresenceProjectionGroup, []string{projectionTopics.Identity, projectionTopics.Room, projectionTopics.Governance}, log, metrics)
		if consumerErr != nil {
			log.Error("create presence access projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("presence-access-projection", consumer)
		defer consumer.Close()
		handler := accessprojection.NewHandler(accessprojection.NamespacePresence, redis, projectionTopics, metrics)
		run("presence-access-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}
	if roles["room-identity-projection"] {
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.RoomProjectionGroup, []string{projectionTopics.Identity}, log, metrics)
		if consumerErr != nil {
			log.Error("create room identity projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("room-identity-projection", consumer)
		defer consumer.Close()
		handler := accessprojection.NewHandler(accessprojection.NamespaceRoom, redis, projectionTopics, metrics)
		run("room-identity-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}
	if roles["query-message-projection"] {
		topics := queryprojection.Topics{Identity: cfg.Kafka.IdentityDomainTopic, Danmaku: cfg.Kafka.DanmakuTopic, Gift: cfg.Kafka.GiftTopic, Room: cfg.Kafka.RoomDomainTopic, Stats: cfg.Kafka.StatsTopic}
		consumer, consumerErr := mq.NewConsumerWithConfig(kafkaCfg, cfg.Kafka.QueryProjectionGroup, []string{topics.Identity, topics.Danmaku, topics.Gift, topics.Room, topics.Stats}, log, metrics)
		if consumerErr != nil {
			log.Error("create query message projection consumer", "error", consumerErr)
			os.Exit(1)
		}
		consumer.WithDeadLetterWriter(dlqWriter)
		readiness.AddConsumer("query-message-projection", consumer)
		defer consumer.Close()
		handler := queryprojection.NewHandler(queryprojection.NewRepository(queryDB), topics)
		run("query-message-projection", func(ctx context.Context) error { return consumer.Run(ctx, handler) })
	}

	metricsServer := newMetricsServer(cfg.Observability.WorkerMetricsAddr, metrics, cfg.Worker.Roles, readiness)
	serverErr := make(chan error, 1)
	go func() {
		log.Info("worker metrics server started", "addr", cfg.Observability.WorkerMetricsAddr)
		serverErr <- metricsServer.ListenAndServe()
	}()

	log.Info("worker started", "milestone", "M8", "roles", strings.Join(cfg.Worker.Roles, ","), "kafka_brokers", cfg.Kafka.Brokers)
	select {
	case <-ctx.Done():
		log.Info("worker shutdown signal")
	case err := <-componentErr:
		log.Error("worker component stopped unexpectedly", "error", err)
		stop()
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("worker metrics server stopped unexpectedly", "error", err)
			stop()
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = metricsServer.Shutdown(shutdownCtx)

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-shutdownCtx.Done():
		log.Warn("worker graceful shutdown timed out")
	}
	log.Info("worker stopped")
}

func roleSet(roles []string) map[string]bool {
	out := make(map[string]bool, len(roles))
	for _, role := range roles {
		out[role] = true
	}
	return out
}

func shutdownTracing(log *slog.Logger, fn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := fn(ctx); err != nil {
		log.Warn("shutdown tracing", "error", err)
	}
}
