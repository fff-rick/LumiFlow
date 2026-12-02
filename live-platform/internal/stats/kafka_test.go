package stats

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/example/live-platform/internal/mq"
)

type recordingKafkaProducer struct {
	topic string
	key   string
	raw   []byte
}

func (p *recordingKafkaProducer) ProduceSync(_ context.Context, topic, key string, raw []byte) error {
	p.topic, p.key, p.raw = topic, key, append([]byte(nil), raw...)
	return nil
}

func TestKafkaPublisherEmitsCurrentStats(t *testing.T) {
	producer := &recordingKafkaProducer{}
	if err := NewKafkaPublisher(producer, "live.stats.v1").PublishStats(context.Background(), 9, Snapshot{ViewerCount: 20, LikeCount: 30}); err != nil {
		t.Fatal(err)
	}
	var envelope mq.Envelope
	if err := json.Unmarshal(producer.raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if producer.topic != "live.stats.v1" || producer.key != "9" || envelope.EventID == "" || envelope.EventType != mq.EventTypeRoomStatsUpdated || envelope.RoomID != 9 {
		t.Fatalf("topic=%q key=%q envelope=%+v", producer.topic, producer.key, envelope)
	}
}
