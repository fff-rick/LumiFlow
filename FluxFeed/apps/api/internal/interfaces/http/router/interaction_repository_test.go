package interfaceshttprouter

import (
	applicationinteraction "FluxFeed/internal/application/interaction"
	domaininteraction "FluxFeed/internal/domain/interaction"
	domainmessage "FluxFeed/internal/domain/message"
	inframessage "FluxFeed/internal/infra/persistence/message"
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
	"gorm.io/gorm/clause"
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
		if err := db.Where("user_id IN ?", users).Delete(&inframessage.MessageModel{}).Error; err != nil {
			t.Error(err)
		}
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
	t.Run("bound parameters survive SQL quoting", func(t *testing.T) {
		// Pin the connection so SQL mode changes are limited to this test and restored.
		if err := db.Connection(func(conn *gorm.DB) error {
			var original string
			if err := conn.Raw("SELECT @@SESSION.sql_mode").Scan(&original).Error; err != nil {
				return err
			}
			defer conn.Exec("SET SESSION sql_mode = ?", original)
			boundRepo := infrainteraction.New(conn.Session(&gorm.Session{NewDB: true, Initialized: true}))
			for _, mode := range []string{original, original + ",NO_BACKSLASH_ESCAPES"} {
				if err := conn.Exec("SET SESSION sql_mode = ?", mode).Error; err != nil {
					return err
				}
				const key = "quote'\\?; DROP TABLE interaction_action; -- 中文🚀"
				action, count, delta, err := boundRepo.SetAction(context.Background(), users[0], videos[0], "LIKE", false, key)
				if err != nil || action == nil || action.IdempotencyKey != key || count != 0 || delta != -1 {
					return fmt.Errorf("quoted key changed: action=%+v count=%d delta=%d err=%v", action, count, delta, err)
				}
				if _, _, _, err := boundRepo.SetAction(context.Background(), users[0], videos[0], "LIKE", true, "restore"); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("noop avoids stat write lock and permits shared video guard", func(t *testing.T) {
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatal(tx.Error)
		}
		defer tx.Rollback()
		var video infravideo.VideoModel
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", videos[0]).Take(&video).Error; err != nil {
			t.Fatal(err)
		}
		var stat infravideo.VideoStatModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("video_id = ?", videos[0]).Take(&stat).Error; err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, count, delta, err := repo.SetAction(ctx, users[0], videos[0], "LIKE", true, "noop-new-key")
		if err != nil || count != 1 || delta != 0 {
			t.Fatalf("noop blocked or changed count: %d %d %v", count, delta, err)
		}
	})
	t.Run("visibility writer waits for interaction commit", func(t *testing.T) {
		guarded := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		defer once.Do(func() { close(release) })
		const callback = "g02:pause-shared-video-guard"
		if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "video" {
				close(guarded)
				<-release
			}
		}); err != nil {
			t.Fatal(err)
		}
		defer db.Callback().Query().Remove(callback)
		writeDone := make(chan error, 1)
		go func() {
			_, _, _, err := repo.SetAction(context.Background(), users[0], videos[0], "LIKE", false, "before-offline")
			writeDone <- err
		}()
		select {
		case <-guarded:
		case <-time.After(2 * time.Second):
			t.Fatal("video guard never acquired")
		}
		statusDone := make(chan error, 1)
		go func() {
			statusDone <- db.Model(&infravideo.VideoModel{}).Where("id = ?", videos[0]).Update("status", 3).Error
		}()
		select {
		case err := <-statusDone:
			t.Fatalf("visibility changed before commit: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		once.Do(func() { close(release) })
		if err := <-writeDone; err != nil {
			t.Fatal(err)
		}
		if err := <-statusDone; err != nil {
			t.Fatal(err)
		}
		// Remove the pause callback before checking the rejected request.
		if err := db.Callback().Query().Remove(callback); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := repo.SetAction(context.Background(), users[0], videos[0], "LIKE", true, "after-offline"); !errors.Is(err, domaininteraction.ErrVideoNotFound) {
			t.Fatalf("offline write=%v", err)
		}
		if err := db.Model(&infravideo.VideoModel{}).Where("id = ?", videos[0]).Update("status", 2).Error; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("retry emits postcommit effects once", func(t *testing.T) {
		const callback = "g02:retry-effects"
		attempts := 0
		if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "video_stat" {
				attempts++
				if attempts == 1 {
					tx.AddError(&drivermysql.MySQLError{Number: 1213})
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		defer db.Callback().Query().Remove(callback)
		if err := db.Model(&infravideo.VideoStatModel{}).Where("video_id = ?", videos[0]).Update("comment_count", 7).Error; err != nil {
			t.Fatal(err)
		}
		effects := &g02ActionEffects{}
		service := applicationinteraction.New(repo, applicationinteraction.WithStatCache(effects), applicationinteraction.WithHotScoreRecorder(effects), applicationinteraction.WithMessageWriter(effects))
		result, err := service.Like(context.Background(), users[1], videos[0], "effects")
		if err != nil || result == nil || !result.Active || attempts != 2 || effects.invalidations != 1 || effects.hot != 1 || effects.notifications != 1 {
			t.Fatalf("effects after retry: result=%+v attempts=%d effects=%+v err=%v", result, attempts, effects, err)
		}
		var stat infravideo.VideoStatModel
		if err := db.Where("video_id = ?", videos[0]).Take(&stat).Error; err != nil || stat.CommentCount != 7 || stat.FavoriteCount != 1 {
			t.Fatalf("unrelated counters changed: %+v err=%v", stat, err)
		}
	})

	t.Run("notification duplicate preserves existing content and read state", func(t *testing.T) {
		messages := inframessage.New(db)
		event := &domainmessage.Message{UserID: users[0], Type: "like", Title: "original", Content: "first", EventID: fmt.Sprintf("g02-event-%d", base)}
		start := make(chan struct{})
		failures := make(chan error, 16)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				message, _, err := messages.Create(context.Background(), event, "g02-notify")
				if err != nil || message == nil {
					failures <- fmt.Errorf("notification: %v", err)
				}
			}()
		}
		close(start)
		wg.Wait()
		close(failures)
		for err := range failures {
			t.Error(err)
		}
		var rows int64
		if err := db.Model(&inframessage.MessageModel{}).Where("user_id = ?", users[0]).Count(&rows).Error; err != nil || rows != 1 {
			t.Fatalf("notification rows=%d err=%v", rows, err)
		}
		if _, err := messages.MarkRead(context.Background(), users[0], nil); err != nil {
			t.Fatal(err)
		}
		event.Content = "must not overwrite"
		saved, created, err := messages.Create(context.Background(), event, "g02-notify")
		if err != nil || created || saved == nil || saved.Content != "first" || !saved.IsRead {
			t.Fatalf("duplicate rewrote message: %+v created=%v err=%v", saved, created, err)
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
		{"deadline during failed transaction", &drivermysql.MySQLError{Number: 1213}, 1, false},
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
			if tc.name == "deadline during failed transaction" {
				ctx, cancel = context.WithTimeout(ctx, 25*time.Millisecond)
				defer cancel()
			}
			attempts := 0
			const callback = "g02:deadlock-after-stat-update"
			// Inject after updating and reading the statistics: actions and counters must both roll back.
			if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
				if tx.Statement.Table != "video_stat" {
					return
				}
				attempts++
				if attempts <= tc.failures {
					if tc.name == "deadline during failed transaction" {
						<-ctx.Done()
					}
					tx.AddError(tc.fault)
					if tc.cancel {
						cancel()
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			defer db.Callback().Query().Remove(callback)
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
				if tc.name == "deadline during failed transaction" && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("deadline lost: %v", err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
			}
		})
	}
}

type g02ActionEffects struct{ invalidations, hot, notifications int }

func (e *g02ActionEffects) SetVideoStat(context.Context, *domaininteraction.VideoStat) error {
	return errors.New("unexpected snapshot write")
}
func (e *g02ActionEffects) InvalidateVideoStat(context.Context, int64) error {
	e.invalidations++
	return nil
}
func (e *g02ActionEffects) AddHotScore(context.Context, int64, int, time.Time) error {
	e.hot++
	return nil
}
func (e *g02ActionEffects) CreateFromEvent(context.Context, int64, string, string, string, string, string) (any, error) {
	e.notifications++
	return nil, nil
}
