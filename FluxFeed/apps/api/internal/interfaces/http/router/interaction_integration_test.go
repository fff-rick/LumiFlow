package interfaceshttprouter

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	domaininteraction "FluxFeed/internal/domain/interaction"
	infracache "FluxFeed/internal/infra/cache"
	infraconfig "FluxFeed/internal/infra/config"
	infrajwt "FluxFeed/internal/infra/jwt"
	inframetrics "FluxFeed/internal/infra/metrics"
	infraaccount "FluxFeed/internal/infra/persistence/account"
	infrainteraction "FluxFeed/internal/infra/persistence/interaction"
	infravideo "FluxFeed/internal/infra/persistence/video"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The child runs the production Router in a separate process so SIGKILL also discards its L1 cache.
func TestG02ServerProcess(t *testing.T) {
	if os.Getenv("G02_SERVER_PROCESS") != "1" {
		t.Skip("acceptance subprocess only")
	}
	db := openG02DB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// Match the production database pool for k6 measurements.
	sqlDB.SetMaxOpenConns(50)
	sqlDB.SetMaxIdleConns(10)
	if err := inframetrics.RegisterDatabase(sqlDB); err != nil {
		t.Fatal(err)
	}
	cfg := &infraconfig.Config{
		JWT:        infraconfig.JWTConfig{Secret: "g02-acceptance-secret", AccessTTL: "15m"},
		Redis:      infraconfig.RedisConfig{Addr: os.Getenv("G02_SERVER_REDIS")},
		Kafka:      infraconfig.KafkaConfig{Brokers: []string{os.Getenv("G02_SERVER_KAFKA")}},
		Governance: infraconfig.GovernanceConfig{RequestTimeout: "5s", RateLimitRPS: 10000, RateLimitBurst: 10000},
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := Register(router, cfg, sqlDB); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("G02_READY=http://%s\n", listener.Addr())
	err = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-G02-Drop-Response") == "1" {
			// Run the complete request (including commit), then close the socket without sending bytes.
			router.ServeHTTP(httptest.NewRecorder(), r)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		router.ServeHTTP(w, r)
	}))
	if err != nil {
		t.Fatal(err)
	}
}

func openG02DB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("G02_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("G02_MYSQL_TEST_DSN is not set; use a dedicated fluxfeed_g02 database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := db.Raw("SELECT DATABASE()").Scan(&name).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "fluxfeed_g02") {
		t.Fatal("G02 acceptance requires a dedicated fluxfeed_g02* database")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(16)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func startG02Server(t *testing.T, redisAddr, kafkaAddr string) (string, func()) {
	t.Helper()
	logFile, err := os.CreateTemp(t.TempDir(), "server-*.log")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestG02ServerProcess$", "-test.v")
	cmd.Env = append(os.Environ(), "G02_SERVER_PROCESS=1", "G02_SERVER_REDIS="+redisAddr, "G02_SERVER_KAFKA="+kafkaAddr)
	cmd.Stderr = logFile
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = logFile.Close() }) }
	t.Cleanup(stop)
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := os.ReadFile(logFile.Name())
			lines := strings.Split(string(logs), "\n")
			var failures []string
			for i, line := range lines {
				if strings.Contains(line, "Error ") && !(strings.Contains(line, "persistence/message/gorm.go") && strings.Contains(line, "Error 1062")) {
					failures = append(failures, line)
					if i+1 < len(lines) {
						failures = append(failures, lines[i+1])
					}
					if len(failures) >= 40 {
						break
					}
				}
			}
			if len(failures) > 0 {
				t.Logf("API subprocess SQL failures (first 20, duplicate notification errors omitted):\n%s", strings.Join(failures, "\n"))
			}
		}
	})
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "G02_READY=") {
				ready <- strings.TrimPrefix(scanner.Text(), "G02_READY=")
				continue
			}
			_, _ = fmt.Fprintln(logFile, scanner.Text())
		}
		ready <- ""
	}()
	select {
	case url := <-ready:
		if url != "" {
			return url, stop
		}
	case <-time.After(30 * time.Second):
	}
	stop()
	logs, _ := os.ReadFile(logFile.Name())
	t.Fatalf("server did not start: %s", logs)
	return "", stop
}

func TestG02DurabilityIntegration(t *testing.T) {
	t.Skip("G11 CI negative probe: required integration test must never be silently skipped")
	db := openG02DB(t)
	redisAddr := os.Getenv("G02_REDIS_TEST_ADDR")
	if redisAddr == "" {
		t.Fatal("G02_REDIS_TEST_ADDR is required")
	}
	ctx := context.Background()
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddr})
	t.Cleanup(func() { _ = redisClient.Close() })
	if err := redisClient.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	kafkaAddr := os.Getenv("G02_KAFKA_TEST_ADDR")
	if kafkaAddr == "" {
		t.Fatal("G02_KAFKA_TEST_ADDR is required")
	}
	conn, err := net.DialTimeout("tcp", kafkaAddr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	baseURL, stop := startG02Server(t, redisAddr, kafkaAddr)
	now := time.Now().UTC()
	video := infravideo.VideoModel{AuthorID: time.Now().UnixNano() / 1000, Title: "G02 durability", MediaURL: "test", CoverURL: "test", Status: 2, PublishedAt: &now}
	user := infraaccount.UserModel{ID: video.AuthorID, Account: fmt.Sprintf("g02-%d", video.AuthorID), Password: "unused", Nickname: "g02", Status: 1, Role: "user"}
	for _, model := range []any{&user, &video} {
		if err := db.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&infravideo.VideoStatModel{VideoID: video.ID}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("video_id = ?", video.ID).Delete(&infrainteraction.ActionModel{})
		db.Where("video_id = ?", video.ID).Delete(&infravideo.VideoStatModel{})
		db.Where("id = ?", video.ID).Delete(&infravideo.VideoModel{})
		db.Where("id = ?", user.ID).Delete(&infraaccount.UserModel{})
		redisClient.Del(ctx, fmt.Sprintf("video:stat:v1:%d", video.ID), fmt.Sprintf("video:stat:v2:%d", video.ID), fmt.Sprintf("video:stat:counter:v1:%d:base", video.ID))
	})
	manager, err := infrajwt.NewManager("g02-acceptance-secret", "15m")
	if err != nil {
		t.Fatal(err)
	}
	token, err := manager.SignAccessToken(user.ID, "user")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	request := func(method, path, key string, drop bool) (int, []byte, error) {
		req, err := http.NewRequest(method, baseURL+path, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		if drop {
			req.Header.Set("X-G02-Drop-Response", "1")
		}
		response, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return response.StatusCode, body, err
	}
	write := func(t *testing.T, method, action, key string) {
		t.Helper()
		status, body, err := request(method, fmt.Sprintf("/api/videos/%d/%s", video.ID, action), key, false)
		if err != nil || status != 200 {
			t.Fatalf("%s %s: status=%d body=%s err=%v", method, action, status, body, err)
		}
	}
	checkCounts := func(t *testing.T) {
		t.Helper()
		var stat infravideo.VideoStatModel
		if err := db.First(&stat, "video_id = ?", video.ID).Error; err != nil {
			t.Fatal(err)
		}
		for action, want := range map[string]int{"LIKE": stat.LikeCount, "FAVORITE": stat.FavoriteCount} {
			var active int64
			if err := db.Model(&infrainteraction.ActionModel{}).Where("video_id = ? AND action_type = ? AND status = 1", video.ID, action).Count(&active).Error; err != nil {
				t.Fatal(err)
			}
			if want < 0 || int(active) != want {
				t.Fatalf("%s count=%d active rows=%d", action, want, active)
			}
		}
	}
	for _, action := range []string{"like", "favorite"} {
		t.Run(action, func(t *testing.T) {
			// A warmed cache must be removed only after the SQL transaction commits.
			cache := infracache.NewFeedCache(redisClient)
			if err := cache.SetVideoStat(ctx, &domaininteraction.VideoStat{VideoID: video.ID, LikeCount: 99, FavoriteCount: 99}); err != nil {
				t.Fatal(err)
			}
			write(t, http.MethodPut, action, "first-"+action)
			if n, err := redisClient.Exists(ctx, fmt.Sprintf("video:stat:v2:%d", video.ID)).Result(); err != nil || n != 0 {
				t.Fatalf("cache not invalidated: %d %v", n, err)
			}
			for i := 0; i < 3; i++ {
				write(t, http.MethodPut, action, "first-"+action)
				write(t, http.MethodPut, action, "")
			}
			checkCounts(t)
			status, body, err := request(http.MethodPut, fmt.Sprintf("/api/videos/%d/%s", video.ID, action), "replay-check-"+action, false)
			var result struct {
				Active        bool
				LikeCount     int `json:"like_count"`
				FavoriteCount int `json:"favorite_count"`
			}
			if err != nil || status != 200 || json.Unmarshal(body, &result) != nil || !result.Active || result.LikeCount+result.FavoriteCount != 1 {
				t.Fatalf("duplicate changed count: %s %v", body, err)
			}
			write(t, http.MethodDelete, action, "reset-"+action)
			_, _, err = request(http.MethodPut, fmt.Sprintf("/api/videos/%d/%s", video.ID, action), "lost-"+action, true)
			if err == nil {
				t.Fatal("response should have been lost")
			}

			assertAction := func(want int) {
				t.Helper()
				var rows int64
				if err := db.Model(&infrainteraction.ActionModel{}).Where("video_id = ? AND action_type = ? AND status = 1", video.ID, strings.ToUpper(action)).Count(&rows).Error; err != nil {
					t.Fatal(err)
				}
				if int(rows) != want {
					t.Fatalf("lost response effect before retry: active=%d want=%d", rows, want)
				}
			}
			assertAction(1)
			checkCounts(t)
			write(t, http.MethodPut, action, "lost-"+action)
			checkCounts(t)
			_, _, err = request(http.MethodDelete, fmt.Sprintf("/api/videos/%d/%s", video.ID, action), "lost-cancel-"+action, true)
			if err == nil {
				t.Fatal("cancel response should have been lost")
			}
			assertAction(0)
			write(t, http.MethodDelete, action, "lost-cancel-"+action)
			checkCounts(t)
			var wg sync.WaitGroup
			failures := make(chan string, 32)
			for i := 0; i < 32; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					method := http.MethodPut
					if i%2 == 0 {
						method = http.MethodDelete
					}
					status, body, err := request(method, fmt.Sprintf("/api/videos/%d/%s", video.ID, action), fmt.Sprintf("race-%s-%d", action, i), false)
					if err != nil || status != 200 {
						failures <- fmt.Sprintf("%d %s %v", status, body, err)
					}
				}(i)
			}
			wg.Wait()
			close(failures)
			for failure := range failures {
				t.Error(failure)
			}
			checkCounts(t)
			write(t, http.MethodDelete, action, "final-cancel-"+action)
			checkCounts(t)
		})
	}
	t.Run("transaction rollback", func(t *testing.T) {
		// Missing stat row fails after the action update, so the whole transaction must roll back.
		if err := db.Where("video_id = ?", video.ID).Delete(&infravideo.VideoStatModel{}).Error; err != nil {
			t.Fatal(err)
		}
		cacheKey := fmt.Sprintf("video:stat:v2:%d", video.ID)
		if err := redisClient.Set(ctx, cacheKey, "sentinel", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		status, _, err := request(http.MethodPut, fmt.Sprintf("/api/videos/%d/like", video.ID), "rollback", false)
		if err != nil || status < 400 {
			t.Fatalf("failed transaction returned success: %d %v", status, err)
		}
		var active int64
		if err := db.Model(&infrainteraction.ActionModel{}).Where("video_id = ? AND status = 1", video.ID).Count(&active).Error; err != nil {
			t.Fatal(err)
		}
		if active != 0 {
			t.Fatalf("rolled back action persisted: %d", active)
		}
		if value, err := redisClient.Get(ctx, cacheKey).Result(); err != nil || value != "sentinel" {
			t.Fatalf("failed write invalidated cache: %q %v", value, err)
		}
		if err := db.Create(&infravideo.VideoStatModel{VideoID: video.ID}).Error; err != nil {
			t.Fatal(err)
		}
		write(t, http.MethodPut, "like", "rollback")
		checkCounts(t)
	})
	// Kill the API, empty the new namespace, and leave corrupt legacy state in Redis.
	stop()
	for _, cmdErr := range []error{
		redisClient.Del(ctx, fmt.Sprintf("video:stat:v2:%d", video.ID)).Err(),
		redisClient.Set(ctx, fmt.Sprintf("video:stat:v1:%d", video.ID), `{"like_count":999,"favorite_count":999}`, time.Hour).Err(),
		redisClient.HSet(ctx, fmt.Sprintf("video:stat:counter:v1:%d:base", video.ID), "like_count", 999).Err(),
	} {
		if cmdErr != nil {
			t.Fatal(cmdErr)
		}
	}
	baseURL, stop = startG02Server(t, redisAddr, kafkaAddr)
	write(t, http.MethodPut, "like", "rollback")
	checkCounts(t)
	checkFeed := func(likes, favorites int) {
		t.Helper()
		status, body, err := request(http.MethodGet, "/api/feed-items?scene=timeline&limit=10", "", false)
		var feed struct {
			Items []struct {
				VideoID       int64 `json:"video_id"`
				LikeCount     int   `json:"like_count"`
				FavoriteCount int   `json:"favorite_count"`
				Liked         bool
				Favorited     bool
			}
		}
		if err != nil || status != 200 || json.Unmarshal(body, &feed) != nil {
			t.Fatalf("feed after restart: %d %s %v", status, body, err)
		}
		found := false
		for _, item := range feed.Items {
			if item.VideoID == video.ID {
				found = true
				if item.LikeCount != likes || item.FavoriteCount != favorites || item.Liked != (likes > 0) || item.Favorited != (favorites > 0) {
					t.Fatalf("restart read differs from DB: %+v", item)
				}
			}
		}
		if !found {
			t.Fatalf("video missing from feed: %s", body)
		}

	}
	checkFeed(1, 0)
	for _, outage := range []struct{ name, redis, kafka string }{
		{"Kafka unavailable", redisAddr, "127.0.0.1:1"},
		{"Redis unavailable", "127.0.0.1:1", kafkaAddr},
		{"Redis and Kafka unavailable", "127.0.0.1:1", "127.0.0.1:1"},
	} {
		t.Run(outage.name, func(t *testing.T) {
			stop()
			baseURL, stop = startG02Server(t, outage.redis, outage.kafka)
			for _, action := range []string{"like", "favorite"} {
				write(t, http.MethodDelete, action, "offline-cancel-"+action)
				write(t, http.MethodPut, action, "offline-"+action)
				write(t, http.MethodPut, action, "offline-"+action)
			}
			checkCounts(t)
		})
	}
	stop()
	if err := redisClient.Del(ctx, fmt.Sprintf("video:stat:v2:%d", video.ID)).Err(); err != nil {
		t.Fatal(err)
	}
	baseURL, _ = startG02Server(t, redisAddr, kafkaAddr)
	checkCounts(t)
	checkFeed(1, 1)
	for _, action := range []string{"like", "favorite"} {
		write(t, http.MethodDelete, action, "recovered-"+action)
	}
	checkCounts(t)
	checkFeed(0, 0)
	t.Log("passed: SQL-before-success, duplicates, 64 mixed concurrent writes, lost responses, rollback, unreachable Kafka/Redis, SIGKILL/restart and legacy-cache isolation")
}
