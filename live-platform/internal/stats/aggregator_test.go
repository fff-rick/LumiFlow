package stats

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeStore struct {
	rooms []int64
	delta map[int64]int64
	snap  map[int64]Snapshot
	last  map[int64]int64
}

func (f *fakeStore) ActiveRooms(context.Context, time.Time, int64) ([]int64, error) {
	return f.rooms, nil
}
func (f *fakeStore) TakeLikeDelta(_ context.Context, id int64) (int64, error) {
	d := f.delta[id]
	f.delta[id] = 0
	return d, nil
}
func (f *fakeStore) RestoreLikeDelta(_ context.Context, id, delta int64) error {
	f.delta[id] += delta
	return nil
}
func (f *fakeStore) Snapshot(_ context.Context, id int64) (Snapshot, error) { return f.snap[id], nil }
func (f *fakeStore) LastPublishedViewer(_ context.Context, id int64) (int64, bool, error) {
	v, ok := f.last[id]
	return v, ok, nil
}
func (f *fakeStore) SetPublishedViewer(_ context.Context, id, v int64, _ time.Duration) error {
	if f.last == nil {
		f.last = map[int64]int64{}
	}
	f.last[id] = v
	return nil
}

type fakePublisher struct{ count int }

func (f *fakePublisher) Publish(context.Context, string, any) error { f.count++; return nil }

type fakeProjectionPublisher struct {
	count    int
	err      error
	snapshot Snapshot
}

func (f *fakeProjectionPublisher) PublishStats(_ context.Context, _ int64, snapshot Snapshot) error {
	f.count++
	f.snapshot = snapshot
	return f.err
}

func TestAggregatorRetriesProjectionFailureWithoutLosingDelta(t *testing.T) {
	store := &fakeStore{rooms: []int64{1}, delta: map[int64]int64{1: 10}, snap: map[int64]Snapshot{1: {ViewerCount: 2, LikeCount: 100}}}
	projection := &fakeProjectionPublisher{err: errors.New("Kafka unavailable")}
	aggregator := NewAggregator(slog.New(slog.NewTextHandler(io.Discard, nil)), store, &fakePublisher{}, time.Second, time.Minute, 100).
		WithProjectionPublisher(projection)
	if err := aggregator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.delta[1] != 10 || aggregator.projected[1] {
		t.Fatal("failed projection lost retry state")
	}
	projection.err = nil
	if err := aggregator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if projection.count != 2 || projection.snapshot.LikeCount != 100 || projection.snapshot.LikeDelta != 10 || store.delta[1] != 0 || !aggregator.projected[1] {
		t.Fatalf("retry failed: publisher=%+v delta=%d", projection, store.delta[1])
	}
	if err := aggregator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if projection.count != 2 {
		t.Fatal("successful projection was retried again")
	}
}

func TestAggregatorPublishesDeltaAndViewerChanges(t *testing.T) {
	store := &fakeStore{rooms: []int64{1}, delta: map[int64]int64{1: 10}, snap: map[int64]Snapshot{1: {ViewerCount: 2, LikeCount: 100}}}
	pub := &fakePublisher{}
	projection := &fakeProjectionPublisher{}
	a := NewAggregator(slog.New(slog.NewTextHandler(io.Discard, nil)), store, pub, time.Second, time.Minute, 100).WithProjectionPublisher(projection)
	if err := a.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pub.count != 1 || projection.count != 1 {
		t.Fatalf("publish count=%d projection count=%d", pub.count, projection.count)
	}
	if err := a.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pub.count != 1 || projection.count != 1 {
		t.Fatalf("unchanged snapshot should not publish, count=%d projection=%d", pub.count, projection.count)
	}
	store.snap[1] = Snapshot{ViewerCount: 3, LikeCount: 100}
	if err := a.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pub.count != 2 || projection.count != 2 {
		t.Fatalf("viewer change should publish, count=%d projection=%d", pub.count, projection.count)
	}
}

func TestAggregatorSeedsProjectionWithoutDuplicateRealtimeBroadcast(t *testing.T) {
	store := &fakeStore{
		rooms: []int64{1}, delta: map[int64]int64{},
		snap: map[int64]Snapshot{1: {ViewerCount: 2, LikeCount: 100}}, last: map[int64]int64{1: 2},
	}
	realtimePublisher := &fakePublisher{}
	projection := &fakeProjectionPublisher{}
	aggregator := NewAggregator(slog.New(slog.NewTextHandler(io.Discard, nil)), store, realtimePublisher, time.Second, time.Minute, 100).
		WithProjectionPublisher(projection)

	if err := aggregator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if realtimePublisher.count != 0 || projection.count != 1 {
		t.Fatalf("realtime=%d projection=%d", realtimePublisher.count, projection.count)
	}
	if err := aggregator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if projection.count != 1 {
		t.Fatalf("unchanged projection republished %d times", projection.count)
	}
}
