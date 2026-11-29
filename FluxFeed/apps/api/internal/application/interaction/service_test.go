package applicationinteraction

import (
	"context"
	"errors"
	"testing"

	domaininteraction "FluxFeed/internal/domain/interaction"
)

type actionCommitRepo struct {
	domaininteraction.Repository
	committed bool
	fail      bool
	cancel    context.CancelFunc
	calls     int
}

func (r *actionCommitRepo) SetAction(_ context.Context, userID, videoID int64, actionType string, active bool, key string) (*domaininteraction.Action, int, int, error) {
	r.calls++
	if r.fail {
		return nil, 0, 0, errors.New("commit failed")
	}
	r.committed = true
	if r.cancel != nil {
		r.cancel()
	}
	return &domaininteraction.Action{UserID: userID, VideoID: videoID, ActionType: actionType, Status: domaininteraction.ActionStatusActive}, 1, 1, nil
}

type actionInvalidator struct {
	repo  *actionCommitRepo
	calls int
	t     *testing.T
}

func (c *actionInvalidator) SetVideoStat(context.Context, *domaininteraction.VideoStat) error {
	c.t.Fatal("must invalidate instead of publishing a potentially old snapshot")
	return nil
}
func (c *actionInvalidator) InvalidateVideoStat(ctx context.Context, _ int64) error {
	c.calls++
	if !c.repo.committed || ctx.Err() != nil {
		c.t.Fatal("invalidation must follow commit and survive a lost request")
	}
	if _, ok := ctx.Deadline(); !ok {
		c.t.Fatal("cache cleanup needs a timeout")
	}
	return errors.New("redis unavailable")
}
func TestActionCommitBeforeCache(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "cache failure after commit", true: "commit failure"}[fail], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repo := &actionCommitRepo{fail: fail, cancel: cancel}
			cache := &actionInvalidator{repo: repo, t: t}
			result, err := New(repo, WithStatCache(cache)).Like(ctx, 42, 1001, "retry")
			if fail {
				if err == nil || cache.calls != 0 {
					t.Fatalf("failed commit: result=%+v err=%v invalidations=%d", result, err, cache.calls)
				}
				return
			}
			if err != nil || !result.Active || result.LikeCount != 1 || cache.calls != 1 || repo.calls != 1 {
				t.Fatalf("cache failure must preserve the single committed write: %+v %v", result, err)
			}
		})
	}
}
