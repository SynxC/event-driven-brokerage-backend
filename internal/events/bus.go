package events

import (
	"context"
	"errors"
	"hash/fnv"
	"sync"
)

// ErrBrokerUnavailable simulates a Kafka / Redpanda outage (C7).
var ErrBrokerUnavailable = errors.New("events: message broker unavailable")

// Record is one message stored on a topic partition.
type Record struct {
	Partition int
	Offset    int64
	Key       string
	Value     []byte
}

// Producer publishes keyed messages to the event backbone (Kafka / Redpanda).
type Producer interface {
	Produce(ctx context.Context, key string, value []byte) (partition int, offset int64, err error)
}

// ConsumerGroup reads messages from assigned partitions and commits offsets
// explicitly only after downstream persistence succeeds (FR-10, C3).
type ConsumerGroup interface {
	Poll(ctx context.Context, group string) (Record, bool, error)
	Commit(ctx context.Context, group string, partition int, nextOffset int64) error
	Lag(group string) int64
}

// MemoryBroker is an in-memory multi-partition Kafka/Redpanda-compatible log
// with explicit consumer group offsets, partition-by-key hashing, replay
// reset (C9), and outage injection (C7).
type MemoryBroker struct {
	mu          sync.Mutex
	partitions  [][]Record
	offsets     map[string][]int64 // group -> partition -> next offset
	unavailable bool
}

func NewMemoryBroker(numPartitions int) *MemoryBroker {
	if numPartitions <= 0 {
		numPartitions = 4
	}
	return &MemoryBroker{
		partitions: make([][]Record, numPartitions),
		offsets:    map[string][]int64{},
	}
}

func (b *MemoryBroker) SetUnavailable(down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.unavailable = down
}

func (b *MemoryBroker) PartitionForKey(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32()) % len(b.partitions)
}

func (b *MemoryBroker) Produce(_ context.Context, key string, value []byte) (int, int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.unavailable {
		return 0, 0, ErrBrokerUnavailable
	}
	p := b.PartitionForKey(key)
	offset := int64(len(b.partitions[p]))
	cp := append([]byte(nil), value...)
	b.partitions[p] = append(b.partitions[p], Record{
		Partition: p,
		Offset:    offset,
		Key:       key,
		Value:     cp,
	})
	return p, offset, nil
}

func (b *MemoryBroker) ensureGroupLocked(group string) []int64 {
	offs, ok := b.offsets[group]
	if !ok {
		offs = make([]int64, len(b.partitions))
		b.offsets[group] = offs
	}
	return offs
}

func (b *MemoryBroker) Poll(_ context.Context, group string) (Record, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.unavailable {
		return Record{}, false, ErrBrokerUnavailable
	}
	offs := b.ensureGroupLocked(group)
	for p := range b.partitions {
		if offs[p] < int64(len(b.partitions[p])) {
			return b.partitions[p][offs[p]], true, nil
		}
	}
	return Record{}, false, nil
}

func (b *MemoryBroker) Commit(_ context.Context, group string, partition int, nextOffset int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.unavailable {
		return ErrBrokerUnavailable
	}
	offs := b.ensureGroupLocked(group)
	if nextOffset > offs[partition] {
		offs[partition] = nextOffset
	}
	return nil
}

// ResetGroup resets all partition offsets for group back to 0 so all events
// are replayed (C9).
func (b *MemoryBroker) ResetGroup(group string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.offsets[group] = make([]int64, len(b.partitions))
}

func (b *MemoryBroker) Lag(group string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	offs := b.ensureGroupLocked(group)
	var lag int64
	for p := range b.partitions {
		diff := int64(len(b.partitions[p])) - offs[p]
		if diff > 0 {
			lag += diff
		}
	}
	return lag
}
