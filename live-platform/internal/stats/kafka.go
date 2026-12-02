package stats

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/example/live-platform/internal/idgen"
	"github.com/example/live-platform/internal/mq"
)

type KafkaProducer interface {
	ProduceSync(context.Context, string, string, []byte) error
}

type KafkaPublisher struct {
	producer KafkaProducer
	topic    string
}

func NewKafkaPublisher(producer KafkaProducer, topic string) *KafkaPublisher {
	return &KafkaPublisher{producer: producer, topic: strings.TrimSpace(topic)}
}

func (p *KafkaPublisher) PublishStats(ctx context.Context, roomID int64, snapshot Snapshot) error {
	if p.producer == nil || p.topic == "" {
		return errors.New("stats Kafka publisher is not configured")
	}
	envelope, err := mq.NewEnvelopeContext(ctx, idgen.New(), mq.EventTypeRoomStatsUpdated, roomID, snapshot)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	return p.producer.ProduceSync(ctx, p.topic, strconv.FormatInt(roomID, 10), raw)
}
