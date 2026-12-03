package events

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// KafkaBroker implements Producer and ConsumerGroup against Kafka or Redpanda
// using franz-go. Auto-commit is disabled so offsets are committed explicitly
// only after the Ledger database transaction commits (FR-10, NFR-2, C3).
type KafkaBroker struct {
	topic   string
	client  *kgo.Client
	mu      sync.Mutex
	pending []Record
	lag     atomic.Int64
}

// NewKafkaBroker connects to one or more Kafka/Redpanda brokers for the given
// topic and consumer group. Records are partitioned by Key (customer_id) so
// each Customer's events stay strictly ordered (FR-6, NFR-3).
func NewKafkaBroker(seeds []string, topic, group string) (*KafkaBroker, error) {
	if len(seeds) == 0 || topic == "" || group == "" {
		return nil, errors.New("events: seeds, topic, and group are required")
	}
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(seeds...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.AllowAutoTopicCreation(),
	)
	if err != nil {
		return nil, fmt.Errorf("events: create kafka client: %w", err)
	}
	return &KafkaBroker{
		topic:  topic,
		client: cl,
	}, nil
}

func (k *KafkaBroker) Close() {
	k.client.Close()
}

func (k *KafkaBroker) Produce(ctx context.Context, key string, value []byte) (int, int64, error) {
	rec := &kgo.Record{
		Topic: k.topic,
		Key:   []byte(key),
		Value: value,
	}
	res := k.client.ProduceSync(ctx, rec)
	if err := res.FirstErr(); err != nil {
		return 0, 0, fmt.Errorf("%w: %v", ErrBrokerUnavailable, err)
	}
	return int(rec.Partition), rec.Offset, nil
}

func (k *KafkaBroker) Poll(ctx context.Context, _ string) (Record, bool, error) {
	k.mu.Lock()
	if len(k.pending) > 0 {
		rec := k.pending[0]
		k.pending = k.pending[1:]
		k.lag.Store(int64(len(k.pending)))
		k.mu.Unlock()
		return rec, true, nil
	}
	k.mu.Unlock()

	pollCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()

	fetches := k.client.PollFetches(pollCtx)
	if errs := fetches.Errors(); len(errs) > 0 {
		if errors.Is(errs[0].Err, context.DeadlineExceeded) || errors.Is(errs[0].Err, context.Canceled) {
			return Record{}, false, nil
		}
		return Record{}, false, fmt.Errorf("%w: %v", ErrBrokerUnavailable, errs[0].Err)
	}

	var batch []Record
	fetches.EachRecord(func(r *kgo.Record) {
		batch = append(batch, Record{
			Partition: int(r.Partition),
			Offset:    r.Offset,
			Key:       string(r.Key),
			Value:     append([]byte(nil), r.Value...),
		})
	})
	if len(batch) == 0 {
		return Record{}, false, nil
	}

	k.mu.Lock()
	k.pending = append(k.pending, batch[1:]...)
	k.lag.Store(int64(len(k.pending)))
	k.mu.Unlock()
	return batch[0], true, nil
}

func (k *KafkaBroker) Commit(ctx context.Context, _ string, partition int, nextOffset int64) error {
	offsets := map[string]map[int32]kgo.EpochOffset{
		k.topic: {
			int32(partition): {Epoch: -1, Offset: nextOffset},
		},
	}
	var commitErr error
	k.client.CommitOffsetsSync(ctx, offsets, func(_ *kgo.Client, _ *kmsg.OffsetCommitRequest, resp *kmsg.OffsetCommitResponse, err error) {
		if err != nil {
			commitErr = err
			return
		}
		if resp != nil {
			for _, t := range resp.Topics {
				for _, p := range t.Partitions {
					if p.ErrorCode != 0 {
						commitErr = fmt.Errorf("kafka offset commit error code %d", p.ErrorCode)
						return
					}
				}
			}
		}
	})
	if commitErr != nil {
		return fmt.Errorf("%w: %v", ErrBrokerUnavailable, commitErr)
	}
	return nil
}

func (k *KafkaBroker) Lag(_ string) int64 {
	return k.lag.Load()
}
