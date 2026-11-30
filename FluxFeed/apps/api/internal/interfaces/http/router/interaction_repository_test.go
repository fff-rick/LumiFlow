package interfaceshttprouter

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	infraaccount "FluxFeed/internal/infra/persistence/account"
	infrainteraction "FluxFeed/internal/infra/persistence/interaction"
	infravideo "FluxFeed/internal/infra/persistence/video"

	drivermysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// Exercise real InnoDB cold unique-key insertion, not a pre-warmed single-video fixture.
func TestG02ActionRepositoryIntegration(t *testing.T) {
	db := openG02DB(t)
	_, stop := startG02Server(t, "127.0.0.1:1", "127.0.0.1:1")
	stop() // Production migrations complete before repository-only fault injection.
	const workers = 32
	base := time.Now().UnixMicro()
	var users []int64
	var videos []int64
	t.Cleanup(func() {
		for _, model := range []any{&infrainteraction.ActionModel{}, &infravideo.VideoStatModel{}} {
			if err := db.Where("video_id IN ?", videos).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
		if err := db.Where("id IN ?", videos).Delete(&infravideo.VideoModel{}).Error; err != nil {
			t.Error(err)
		}
		if err := db.Where("id IN ?", users).Delete(&infraaccount.UserModel{}).Error; err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < workers; i++ {
		user := infraaccount.UserModel{ID: base + int64(i), Account: fmt.Sprintf("g02-repo-%d", base+int64(i)), Password: "unused", Nickname: "g02", Status: 1, Role: "user"}
		video := infravideo.VideoModel{AuthorID: user.ID, Title: "G02 cold writes", MediaURL: "test", CoverURL: "test", Status: 2}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		users = append(users, user.ID)
		if err := db.Create(&video).Error; err != nil {
			t.Fatal(err)
		}
		videos = append(videos, video.ID)
		if err := db.Create(&infravideo.VideoStatModel{VideoID: video.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := infrainteraction.New(db)
	t.Run("cold cross-video inserts", func(t *testing.T) {
		for round := 0; round < 5; round++ {
			if err := db.Where("video_id IN ?", videos).Delete(&infrainteraction.ActionModel{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&infravideo.VideoStatModel{}).Where("video_id IN ?", videos).Updates(map[string]any{"like_count": 0, "favorite_count": 0}).Error; err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			failures := make(chan error, workers*2)
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				for _, kind := range []string{"LIKE", "FAVORITE"} {
					wg.Add(1)
					go func(i int, kind string) {
						defer wg.Done()
						<-start
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						_, count, delta, err := repo.SetAction(ctx, users[i], videos[i], kind, true, fmt.Sprintf("cold-%d-%s", round, kind))
						if err != nil || count != 1 || delta != 1 {
							failures <- fmt.Errorf("cold: count=%d delta=%d err=%v", count, delta, err)
						}
					}(i, kind)
				}
			}
			close(start)
			wg.Wait()
			close(failures)
			for err := range failures {
				t.Error(err)
			}
			var stats []infravideo.VideoStatModel
			if err := db.Where("video_id IN ?", videos).Find(&stats).Error; err != nil {
				t.Fatal(err)
			}
			for _, stat := range stats {
				if stat.LikeCount != 1 || stat.FavoriteCount != 1 {
					t.Errorf("bad counters: %+v", stat)
				}
			}
		}
	})
	for _, tc := range []struct {
		name     string
		fault    error
		failures int
		cancel   bool
	}{
		{"retry rollback and success", &drivermysql.MySQLError{Number: 1213}, 1, false},
		{"retry exhausted", &drivermysql.MySQLError{Number: 1213}, 3, false},
		{"cancel retry wait", &drivermysql.MySQLError{Number: 1213}, 1, true},
		{"lock timeout is not retried", &drivermysql.MySQLError{Number: 1205}, 1, false},
		{"ambiguous network failure is not retried", errors.New("connection lost"), 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Where("video_id = ?", videos[0]).Delete(&infrainteraction.ActionModel{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&infravideo.VideoStatModel{}).Where("video_id = ?", videos[0]).Update("like_count", 0).Error; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts := 0
			const callback = "g02:deadlock-after-stat-update"
			// Inject after the last SQL statement: actions and counters must both roll back.
			if err := db.Callback().Delete().After("gorm:delete").Register(callback, func(tx *gorm.DB) {
				if tx.Statement.Table != "user_interest_embedding" {
					return
				}
				attempts++
				if attempts <= tc.failures {
					tx.AddError(tc.fault)
					if tc.cancel {
						cancel()
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			defer db.Callback().Delete().Remove(callback)
			action, count, delta, err := repo.SetAction(ctx, users[0], videos[0], "LIKE", true, "retry")
			wantAttempts := tc.failures
			if tc.name == "retry rollback and success" {
				wantAttempts++
			}
			if attempts != wantAttempts {
				t.Fatalf("attempts=%d want=%d", attempts, wantAttempts)
			}
			var stat infravideo.VideoStatModel
			if loadErr := db.Where("video_id = ?", videos[0]).Take(&stat).Error; loadErr != nil {
				t.Fatal(loadErr)
			}
			var rows int64
			if loadErr := db.Model(&infrainteraction.ActionModel{}).Where("video_id = ?", videos[0]).Count(&rows).Error; loadErr != nil {
				t.Fatal(loadErr)
			}
			if tc.name == "retry rollback and success" {
				if err != nil || action == nil || !action.Active() || count != 1 || delta != 1 || stat.LikeCount != 1 || rows != 1 {
					t.Fatalf("retry lost/duplicated effect: action=%+v count=%d delta=%d SQL=%+v rows=%d err=%v", action, count, delta, stat, rows, err)
				}
				_, count, delta, err = repo.SetAction(context.Background(), users[0], videos[0], "LIKE", false, "retry")
				if err != nil || count != 1 || delta != 0 {
					t.Fatalf("duplicate key changed existing state: %d %d %v", count, delta, err)
				}
			} else {
				if err == nil || action != nil || count != 0 || delta != 0 || stat.LikeCount != 0 || rows != 0 {
					t.Fatalf("failed attempt leaked state: action=%+v count=%d delta=%d SQL=%+v rows=%d err=%v", action, count, delta, stat, rows, err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
			}
		})
	}
}
