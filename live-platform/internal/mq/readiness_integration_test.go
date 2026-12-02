package mq

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestConsumerReadinessWithRealIdleKafka(t *testing.T) {
	brokers := strings.TrimSpace(os.Getenv("P6_KAFKA_TEST_BROKERS"))
	if brokers == "" {
		t.Skip("P6_KAFKA_TEST_BROKERS is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	client, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(brokers, ",")...))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	topic := fmt.Sprintf("p6-readiness-%d", time.Now().UnixNano())
	create := kmsg.NewPtrCreateTopicsRequest()
	create.Topics = []kmsg.CreateTopicsRequestTopic{{Topic: topic, NumPartitions: 3, ReplicationFactor: 1}}
	response, err := client.Request(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range response.(*kmsg.CreateTopicsResponse).Topics {
		if row.ErrorCode != 0 {
			t.Fatalf("create topic failed: %d", row.ErrorCode)
		}
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		request := kmsg.NewPtrDeleteTopicsRequest()
		request.TopicNames = []string{topic}
		_, _ = client.Request(cleanup, request)
	}()
	consumer, err := NewConsumer(strings.Split(brokers, ","), topic+"-group", []string{topic}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := consumer.Readiness(ctx, 0); err == nil {
		t.Fatal("consumer was ready before joining")
	}
	gate := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(gate) })
	var handled atomic.Int64
	done := make(chan error, 1)
	go func() {
		done <- consumer.Run(ctx, handlerFunc(func(ctx context.Context, record Record) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-gate:
				handled.Add(1)
				return nil
			}
		}))
	}()
	defer func() {
		cancel()
		closed := make(chan struct{})
		go func() {
			consumer.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("consumer shutdown hung after cancellation")
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("consumer loop did not exit after cancellation")
		}
	}()
	wait := func(ready bool) {
		t.Helper()
		for ctx.Err() == nil {
			probe, stop := context.WithTimeout(ctx, time.Second)
			err := consumer.Readiness(probe, 0)
			stop()
			if (err == nil) == ready && (ready || strings.Contains(err.Error(), "exceeds")) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("readiness did not become %t before deadline", ready)
	}
	wait(true)
	if handled.Load() != 0 {
		t.Fatal("idle readiness required a record")
	}
	for i := 0; i < 5; i++ {
		if err := client.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte("same-partition"), Value: []byte("test")}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	wait(false)
	release.Do(func() { close(gate) })
	wait(true)
	if handled.Load() != 5 {
		t.Fatalf("expected 5 consumed records, got %d", handled.Load())
	}
}
