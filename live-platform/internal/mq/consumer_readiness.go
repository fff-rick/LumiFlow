package mq

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

type topicPartition struct {
	topic     string
	partition int32
}

type partitionReadiness struct {
	highKnown     bool
	nextKnown     bool
	highWatermark int64
	nextOffset    int64
	fetchFailed   bool
}

type consumerReadiness struct {
	mu         sync.RWMutex
	joined     bool
	generation uint64
	partitions map[topicPartition]partitionReadiness
}

func newConsumerReadiness() *consumerReadiness {
	return &consumerReadiness{partitions: make(map[topicPartition]partitionReadiness)}
}

func (r *consumerReadiness) assigned(assigned map[string][]int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.joined = true
	r.generation++
	for topic, partitions := range assigned {
		for _, partition := range partitions {
			r.partitions[topicPartition{topic: topic, partition: partition}] = partitionReadiness{}
		}
	}
}

func (r *consumerReadiness) revoked(revoked map[string][]int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.joined = false
	r.generation++
	for topic, partitions := range revoked {
		for _, partition := range partitions {
			delete(r.partitions, topicPartition{topic: topic, partition: partition})
		}
	}
}

func (r *consumerReadiness) observed(topic string, partition int32, highWatermark int64, firstOffset *int64, fetchErr error) {
	key := topicPartition{topic: topic, partition: partition}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.partitions[key]
	if !ok {
		return
	}
	state.fetchFailed = fetchErr != nil
	if fetchErr == nil {
		if !state.highKnown || highWatermark > state.highWatermark {
			state.highWatermark = highWatermark
		}
		state.highKnown = true
		if !state.nextKnown {
			state.nextKnown = true
			state.nextOffset = highWatermark
			if firstOffset != nil {
				state.nextOffset = *firstOffset
			}
		}
	}
	r.partitions[key] = state
}

func (r *consumerReadiness) committed(topic string, partition int32, nextOffset int64) {
	key := topicPartition{topic: topic, partition: partition}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.partitions[key]
	if !ok {
		return
	}
	state.nextKnown = true
	state.nextOffset = nextOffset
	r.partitions[key] = state
}

type offsetRequester interface {
	RequestSharded(context.Context, kmsg.Request) []kgo.ResponseShard
	CommittedOffsets() map[string]map[int32]kgo.EpochOffset
}

// Empty successful fetches are not returned by PollRecords, so readiness must query broker offsets.
func (r *consumerReadiness) refresh(ctx context.Context, client offsetRequester) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.RLock()
	if !r.joined {
		r.mu.RUnlock()
		return errors.New("consumer has not joined its group")
	}
	generation := r.generation
	partitions := make(map[topicPartition]struct{}, len(r.partitions))
	for key := range r.partitions {
		partitions[key] = struct{}{}
	}
	r.mu.RUnlock()
	if len(partitions) == 0 {
		return nil
	}
	ends, err := listPartitionOffsets(ctx, client, partitions, -1)
	if err != nil {
		return err
	}
	starts, err := listPartitionOffsets(ctx, client, partitions, -2)
	if err != nil {
		return err
	}
	committed := client.CommittedOffsets()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.joined || generation != r.generation {
		return errors.New("consumer assignment changed during readiness check")
	}
	for key, state := range r.partitions {
		state.highKnown = true
		state.highWatermark = ends[key]
		if !state.nextKnown {
			state.nextOffset = starts[key]
			if offset, ok := committed[key.topic][key.partition]; ok && offset.Offset >= 0 {
				state.nextOffset = offset.Offset
			}
			state.nextKnown = true
		}
		if state.nextOffset < starts[key] {
			state.nextOffset = starts[key]
		}
		if state.nextOffset > ends[key] {
			return fmt.Errorf("consumer offset exceeds broker end for %s[%d]", key.topic, key.partition)
		}
		r.partitions[key] = state
	}
	return nil
}

func listPartitionOffsets(ctx context.Context, client offsetRequester, partitions map[topicPartition]struct{}, timestamp int64) (map[topicPartition]int64, error) {
	req := kmsg.NewPtrListOffsetsRequest()
	topics := make(map[string][]kmsg.ListOffsetsRequestTopicPartition)
	for key := range partitions {
		partition := kmsg.NewListOffsetsRequestTopicPartition()
		partition.Partition, partition.Timestamp = key.partition, timestamp
		topics[key.topic] = append(topics[key.topic], partition)
	}
	for topic, partitions := range topics {
		req.Topics = append(req.Topics, kmsg.ListOffsetsRequestTopic{Topic: topic, Partitions: partitions})
	}
	offsets := make(map[topicPartition]int64, len(partitions))
	for _, shard := range client.RequestSharded(ctx, req) {
		if shard.Err != nil {
			return nil, fmt.Errorf("query consumer offsets: %w", shard.Err)
		}
		response, ok := shard.Resp.(*kmsg.ListOffsetsResponse)
		if !ok {
			return nil, errors.New("unexpected consumer offsets response")
		}
		for _, topic := range response.Topics {
			for _, partition := range topic.Partitions {
				if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
					return nil, fmt.Errorf("query offsets for %s[%d]: %w", topic.Topic, partition.Partition, err)
				}
				if partition.Offset < 0 {
					return nil, errors.New("broker returned an unknown consumer offset")
				}
				offsets[topicPartition{topic.Topic, partition.Partition}] = partition.Offset
			}
		}
	}
	for key := range partitions {
		if _, ok := offsets[key]; !ok {
			return nil, fmt.Errorf("broker omitted offsets for %s[%d]", key.topic, key.partition)
		}
	}
	return offsets, nil
}

func (r *consumerReadiness) check(maxLag int64) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.joined {
		return errors.New("consumer has not joined its group")
	}
	var totalLag int64
	for key, state := range r.partitions {
		if state.fetchFailed {
			return fmt.Errorf("fetch failed for %s[%d]", key.topic, key.partition)
		}
		if !state.highKnown || !state.nextKnown {
			return fmt.Errorf("offset is unknown for %s[%d]", key.topic, key.partition)
		}
		lag := state.highWatermark - state.nextOffset
		if lag > 0 {
			totalLag += lag
			if totalLag > maxLag {
				return fmt.Errorf("consumer lag %d exceeds maximum %d", totalLag, maxLag)
			}
		}
	}
	return nil
}
