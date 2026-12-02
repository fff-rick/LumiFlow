package mq

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type fakeOffsetRequester struct {
	start, end int64
	committed  int64
	err        error
	errorCode  int16
	omit       bool
	onRequest  func()
}

func (f *fakeOffsetRequester) CommittedOffsets() map[string]map[int32]kgo.EpochOffset {
	return map[string]map[int32]kgo.EpochOffset{"events": {0: {Offset: f.committed}}}
}

func (f *fakeOffsetRequester) RequestSharded(_ context.Context, raw kmsg.Request) []kgo.ResponseShard {
	if f.onRequest != nil {
		f.onRequest()
	}
	if f.err != nil {
		return []kgo.ResponseShard{{Err: f.err}}
	}
	var shards []kgo.ResponseShard
	for _, topic := range raw.(*kmsg.ListOffsetsRequest).Topics {
		for _, partition := range topic.Partitions {
			offset := f.end
			if partition.Timestamp == -2 {
				offset = f.start
			}
			response := kmsg.NewPtrListOffsetsResponse()
			if !f.omit {
				response.Topics = []kmsg.ListOffsetsResponseTopic{{Topic: topic.Topic, Partitions: []kmsg.ListOffsetsResponseTopicPartition{{Partition: partition.Partition, Offset: offset, ErrorCode: f.errorCode}}}}
			}
			shards = append(shards, kgo.ResponseShard{Resp: response})
		}
	}
	return shards
}

func TestConsumerReadinessRefreshesIdlePartitionsAndLiveLag(t *testing.T) {
	for _, tc := range []struct {
		name       string
		broker     fakeOffsetRequester
		wantError  string
		fetchError bool
	}{
		{name: "empty partition", broker: fakeOffsetRequester{committed: -1}},
		{name: "retained empty partition", broker: fakeOffsetRequester{start: 7, end: 7, committed: -1}},
		{name: "committed backlog", broker: fakeOffsetRequester{end: 20, committed: 4}, wantError: "exceeds"},
		{name: "new group backlog", broker: fakeOffsetRequester{start: 7, end: 20, committed: -1}, wantError: "exceeds"},
		{name: "broker unavailable", broker: fakeOffsetRequester{err: context.DeadlineExceeded}, wantError: "deadline"},
		{name: "partition denied", broker: fakeOffsetRequester{errorCode: 29}, wantError: "AUTHORIZATION"},
		{name: "missing partition", broker: fakeOffsetRequester{omit: true}, wantError: "omitted"},
		{name: "invalid broker offset", broker: fakeOffsetRequester{end: -1}, wantError: "unknown"},
		{name: "offset beyond end", broker: fakeOffsetRequester{end: 2, committed: 10}, wantError: "exceeds broker end"},
		{name: "fetch failure stays unready", fetchError: true, wantError: "fetch failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newConsumerReadiness()
			r.assigned(map[string][]int32{"events": {0, 1}})
			if tc.fetchError {
				r.observed("events", 0, 0, nil, errors.New("fetch denied"))
			}
			err := r.refresh(context.Background(), &tc.broker)
			if err == nil {
				err = r.check(5)
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
		})
	}
	r := newConsumerReadiness()
	r.assigned(map[string][]int32{"events": {0}})
	broker := &fakeOffsetRequester{committed: -1}
	if err := r.refresh(context.Background(), broker); err != nil {
		t.Fatal(err)
	}
	broker.end = 10
	if err := r.refresh(context.Background(), broker); err != nil {
		t.Fatal(err)
	}
	if err := r.check(1); err == nil {
		t.Fatal("cached empty watermark hid newly produced backlog")
	}
	r.observed("events", 0, 0, nil, nil)
	if err := r.check(1); err == nil {
		t.Fatal("a buffered old fetch hid the refreshed backlog")
	}
	r.committed("events", 0, 10)
	if err := r.check(1); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerReadinessRefreshRejectsRebalanceAndCancellation(t *testing.T) {
	r := newConsumerReadiness()
	r.assigned(map[string][]int32{"events": {0}})
	broker := &fakeOffsetRequester{onRequest: func() {
		r.revoked(map[string][]int32{"events": {0}})
		r.assigned(map[string][]int32{"events": {0}})
	}}
	if err := r.refresh(context.Background(), broker); err == nil || !strings.Contains(err.Error(), "assignment changed") {
		t.Fatalf("stale broker results accepted after rebalance: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	broker.onRequest = func() { t.Fatal("canceled readiness must not query Kafka") }
	if err := r.refresh(ctx, broker); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
