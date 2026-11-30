package interfaceshttprouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	drivermysql "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	infracache "FluxFeed/internal/infra/cache"
	infrajwt "FluxFeed/internal/infra/jwt"
	infraaccount "FluxFeed/internal/infra/persistence/account"
	infrainteraction "FluxFeed/internal/infra/persistence/interaction"
	inframessage "FluxFeed/internal/infra/persistence/message"
	infravideo "FluxFeed/internal/infra/persistence/video"
)

type loadUser struct {
	UserID  int64  `json:"userID"`
	Token   string `json:"token"`
	VideoID int64  `json:"videoID"`
}
type loadConfig struct {
	BaseURL            string     `json:"baseURL"`
	RunID              string     `json:"runID"`
	Mode               string     `json:"mode"`
	VUs                int        `json:"vus"`
	Iterations         int        `json:"iterations"`
	P95MS              int        `json:"p95MS"`
	P99MS              int        `json:"p99MS"`
	Users              []loadUser `json:"users"`
	UnpublishedVideoID int64      `json:"unpublishedVideoID"`
	MissingVideoID     int64      `json:"missingVideoID"`
}

func loadInteger(t *testing.T, name string, fallback, max int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > max {
		t.Fatalf("%s must be 1..%d", name, max)
	}
	return n
}

// This harness provisions isolated fixtures and reconciles SQL after k6; it never exposes a test HTTP endpoint.
func TestG02K6LoadIntegration(t *testing.T) {
	if os.Getenv("G02_K6") != "1" {
		t.Skip("run acceptance/g02/load.sh to enable k6")
	}
	db := openG02DB(t)
	driverConfig, err := drivermysql.ParseDSN(os.Getenv("G02_MYSQL_TEST_DSN"))
	if err != nil || !driverConfig.InterpolateParams {
		t.Fatal("k6 requires production interpolateParams=true; use acceptance/g02/load.sh")
	}
	cfg := loadConfig{
		RunID: os.Getenv("G02_K6_RUN_ID"), Mode: os.Getenv("G02_K6_MODE"),
		VUs: loadInteger(t, "G02_K6_VUS", 2, 80), Iterations: loadInteger(t, "G02_K6_ITERATIONS", 50, 10000),
		P95MS: loadInteger(t, "G02_K6_P95_MS", 300, 60000), P99MS: loadInteger(t, "G02_K6_P99_MS", 1000, 60000),
	}
	if cfg.Mode != "hot" && cfg.Mode != "spread" {
		t.Fatal("G02_K6_MODE must be hot or spread")
	}
	redisAddr, kafkaAddr := os.Getenv("G02_REDIS_TEST_ADDR"), os.Getenv("G02_KAFKA_TEST_ADDR")
	if redisAddr == "" || kafkaAddr == "" {
		t.Fatal("Redis and Kafka addresses are required")
	}
	baseURL, stop := startG02Server(t, redisAddr, kafkaAddr)
	cfg.BaseURL = baseURL
	// Migrations and fixture setup are outside measured traffic.
	authorID := time.Now().UnixMicro()
	var userIDs, videoIDs []int64
	t.Cleanup(func() {
		if len(videoIDs) > 0 {
			for _, model := range []any{&infrainteraction.ActionModel{}, &infravideo.VideoStatModel{}} {
				if err := db.Where("video_id IN ?", videoIDs).Delete(model).Error; err != nil {
					t.Error(err)
				}
			}
			if err := db.Where("id IN ?", videoIDs).Delete(&infravideo.VideoModel{}).Error; err != nil {
				t.Error(err)
			}
		}
		if err := db.Where("user_id = ?", authorID).Delete(&inframessage.MessageModel{}).Error; err != nil {
			t.Error(err)
		}
		if len(userIDs) > 0 {
			if err := db.Where("id IN ?", userIDs).Delete(&infraaccount.UserModel{}).Error; err != nil {
				t.Error(err)
			}
		}
	})
	for i := 0; i <= cfg.VUs; i++ {
		user := infraaccount.UserModel{ID: authorID + int64(i), Account: fmt.Sprintf("g02-load-%d", authorID+int64(i)), Password: "unused", Nickname: "g02-load", Role: "user", Status: 1}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		userIDs = append(userIDs, user.ID)
	}
	now := time.Now().UTC()
	createVideo := func(status int) int64 {
		video := infravideo.VideoModel{AuthorID: authorID, Title: "G02 load", MediaURL: "test", CoverURL: "test", Status: status, PublishedAt: &now}
		if err := db.Create(&video).Error; err != nil {
			t.Fatal(err)
		}
		videoIDs = append(videoIDs, video.ID)
		if err := db.Create(&infravideo.VideoStatModel{VideoID: video.ID}).Error; err != nil {
			t.Fatal(err)
		}
		return video.ID
	}
	hotID := createVideo(2)
	cfg.UnpublishedVideoID = createVideo(1)
	cfg.MissingVideoID = cfg.UnpublishedVideoID + 1000000
	var exists int64
	if err := db.Model(&infravideo.VideoModel{}).Where("id = ?", cfg.MissingVideoID).Count(&exists).Error; err != nil || exists != 0 {
		t.Fatal("missing-video fixture is not unused")
	}
	manager, err := infrajwt.NewManager("g02-acceptance-secret", "15m")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < cfg.VUs; i++ {
		id := hotID
		if cfg.Mode == "spread" {
			id = createVideo(2)
		}
		token, err := manager.SignAccessToken(userIDs[i+1], "user")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Users = append(cfg.Users, loadUser{UserID: userIDs[i+1], Token: token, VideoID: id})
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddr})
	if err := infracache.NewFeedCache(redisClient).InvalidateVideo(context.Background(), hotID, false); err != nil {
		_ = redisClient.Close()
		t.Fatal(err)
	}
	_ = redisClient.Close()
	configPath := filepath.Join(t.TempDir(), "fixture.json")
	content, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, content, 0600); err != nil {
		t.Fatal(err)
	}
	reportDir := os.Getenv("G02_K6_REPORT_DIR")
	if reportDir == "" {
		reportDir = t.TempDir()
	}
	reportDir, err = filepath.Abs(reportDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(reportDir, 0755); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(reportDir, fmt.Sprintf("%s-%dvu", cfg.Mode, cfg.VUs))
	script, err := filepath.Abs("../../../../../../../acceptance/g02/interaction-load.js")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "k6", "run", "--quiet", script)
	cmd.Env = append(os.Environ(), "G02_CONFIG="+configPath, "G02_SUMMARY="+prefix+".summary.json")
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	protocolBefore := readG02SQLProtocol(t, db)
	loadErr := cmd.Run()
	protocolAfter := readG02SQLProtocol(t, db)
	protocolDelta := map[string]uint64{}
	for name, after := range protocolAfter {
		protocolDelta[name] = after - protocolBefore[name]
	}
	protocolJSON, err := json.MarshalIndent(map[string]any{"interpolateParams": driverConfig.InterpolateParams, "before": protocolBefore, "after": protocolAfter, "delta": protocolDelta}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefix+".protocol.json", append(protocolJSON, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
	t.Logf("k6 output (no credentials):\n%s", output.String())
	// Capture the original process before restart resets Prometheus counters.
	metricsResponse, metricsErr := http.Get(baseURL + "/metrics")
	if metricsErr != nil {
		t.Fatal(metricsErr)
	}
	metricsBody, metricsErr := io.ReadAll(metricsResponse.Body)
	_ = metricsResponse.Body.Close()
	if metricsErr != nil || metricsResponse.StatusCode != http.StatusOK {
		t.Fatalf("metrics: %v status=%d", metricsErr, metricsResponse.StatusCode)
	}
	var metricsLines []string
	var exhaustedRetries float64
	for _, line := range strings.Split(string(metricsBody), "\n") {
		if !strings.HasPrefix(line, "gcfeed_interaction_") && !strings.HasPrefix(line, "gcfeed_mysql_") {
			continue
		}
		metricsLines = append(metricsLines, line)
		if strings.HasPrefix(line, "gcfeed_interaction_deadlocks_total{") && strings.Contains(line, `outcome="exhausted"`) {
			fields := strings.Fields(line)
			value, err := strconv.ParseFloat(fields[len(fields)-1], 64)
			if err != nil {
				t.Fatal(err)
			}
			exhaustedRetries += value
		}
	}
	if len(metricsLines) == 0 {
		t.Fatal("missing interaction/database metrics")
	}
	if err := os.WriteFile(prefix+".metrics.prom", []byte(strings.Join(metricsLines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Every actor must have exactly two rows; half finish active, half canceled, so zero lost writes cannot pass.
	expectedActions := map[string]int{}
	expectedCounts := map[int64]int{}
	for _, id := range videoIDs {
		expectedCounts[id] = 0
	}
	for i, user := range cfg.Users {
		status := 2
		if i%2 == 0 {
			status = 1
			expectedCounts[user.VideoID]++
		}
		for _, action := range []string{"LIKE", "FAVORITE"} {
			expectedActions[fmt.Sprintf("%d:%d:%s", user.UserID, user.VideoID, action)] = status
		}
	}
	var actions []infrainteraction.ActionModel
	if err := db.Where("video_id IN ?", videoIDs).Find(&actions).Error; err != nil {
		t.Fatal(err)
	}
	mismatches := []string{}
	if exhaustedRetries != 0 {
		mismatches = append(mismatches, fmt.Sprintf("exhausted deadlock retries=%g", exhaustedRetries))
	}
	if len(actions) != len(expectedActions) {
		mismatches = append(mismatches, fmt.Sprintf("action rows=%d expected=%d", len(actions), len(expectedActions)))
	}
	for _, action := range actions {
		key := fmt.Sprintf("%d:%d:%s", action.UserID, action.VideoID, action.ActionType)
		if expectedActions[key] != action.Status {
			mismatches = append(mismatches, "unexpected action state: "+key)
		}
	}
	var stats []infravideo.VideoStatModel
	if err := db.Where("video_id IN ?", videoIDs).Find(&stats).Error; err != nil {
		t.Fatal(err)
	}
	if len(stats) != len(videoIDs) {
		mismatches = append(mismatches, "missing statistics rows")
	}
	for _, stat := range stats {
		want := expectedCounts[stat.VideoID]
		if stat.LikeCount != want || stat.FavoriteCount != want || stat.CommentCount != 0 {
			mismatches = append(mismatches, fmt.Sprintf("video %d counters differ from expected=%d", stat.VideoID, want))
		}
	}
	// Restart the same production Router and verify viewer flags and converged counts from public reads.
	stop()
	restartedURL, stopRestarted := startG02Server(t, redisAddr, kafkaAddr)
	defer stopRestarted()
	client := &http.Client{Timeout: 10 * time.Second}
	started := time.Now()
	deadline := started.Add(25 * time.Second)
	feedOK := false
	for time.Now().Before(deadline) {
		feedOK = true
		for i, user := range cfg.Users {
			req, err := http.NewRequest(http.MethodGet, restartedURL+"/api/feed-items?scene=timeline&limit=100", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+user.Token)
			response, err := client.Do(req)
			if err != nil {
				feedOK = false
				break
			}
			var feed struct {
				Items []struct {
					VideoID       int64 `json:"video_id"`
					LikeCount     int   `json:"like_count"`
					FavoriteCount int   `json:"favorite_count"`
					Liked         bool
					Favorited     bool
				}
			}
			decodeErr := json.NewDecoder(response.Body).Decode(&feed)
			_ = response.Body.Close()
			found := false
			if response.StatusCode == 200 && decodeErr == nil {
				for _, item := range feed.Items {
					if item.VideoID == user.VideoID {
						found = true
						want := expectedCounts[user.VideoID]
						if item.Liked != (i%2 == 0) || item.Favorited != (i%2 == 0) || item.LikeCount != want || item.FavoriteCount != want {
							feedOK = false
						}
					}
				}
			}
			if !found {
				feedOK = false
			}
			if !feedOK {
				break
			}
		}
		if feedOK {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !feedOK {
		mismatches = append(mismatches, "Feed did not match expected state/counts within 25 seconds after restart")
	}
	report := struct {
		Mode               string                      `json:"mode"`
		VUs                int                         `json:"vus"`
		Iterations         int                         `json:"iterations"`
		ActionRows         int                         `json:"actionRows"`
		ExpectedActionRows int                         `json:"expectedActionRows"`
		Stats              []infravideo.VideoStatModel `json:"stats"`
		ExpectedCounts     map[int64]int               `json:"expectedCounts"`
		Mismatches         []string                    `json:"mismatches"`
		FeedConvergenceMS  int64                       `json:"feedConvergenceMS"`
		ExhaustedRetries   float64                     `json:"exhaustedRetries"`
		K6Passed           bool                        `json:"k6Passed"`
		Passed             bool                        `json:"passed"`
	}{cfg.Mode, cfg.VUs, cfg.Iterations, len(actions), len(expectedActions), stats, expectedCounts, mismatches, time.Since(started).Milliseconds(), exhaustedRetries, loadErr == nil, loadErr == nil && len(mismatches) == 0}
	content, err = json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prefix+".sql.json", append(content, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
	if loadErr != nil || len(mismatches) > 0 {
		t.Fatalf("k6=%v; SQL/Feed mismatches=%v; reports=%s", loadErr, mismatches, prefix)
	}
	t.Logf("PASS: %s %d VUs x %d iterations; SQL rows=%d, counters and restart Feed agree; reports=%s", cfg.Mode, cfg.VUs, cfg.Iterations, len(actions), prefix)
}

// The dedicated MySQL is idle except for this test; these counters expose protocol prepare work.
func readG02SQLProtocol(t *testing.T, db *gorm.DB) map[string]uint64 {
	t.Helper()
	rows, err := db.Raw("SHOW GLOBAL STATUS WHERE Variable_name IN ('Com_stmt_prepare', 'Com_stmt_execute', 'Com_stmt_close')").Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]uint64{}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			t.Fatal(err)
		}
		counts[name], err = strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(counts) != 3 {
		t.Fatalf("missing SQL protocol counters: %v", counts)
	}
	return counts
}
