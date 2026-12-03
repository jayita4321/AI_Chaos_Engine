package main

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	rulesKey  = "chaos:rules"
	statsKey  = "chaos:stats"
	eventsKey = "chaos:events"
	ringSize  = 500
)

// Store wraps Redis: rules (source of truth), counters and a short event log.
// It also tracks how long every rule lookup took so the dashboard can show
// the real cost the proxy adds to healthy traffic.
type Store struct {
	rdb *redis.Client

	mu   sync.Mutex
	ring []time.Duration
	pos  int
}

func NewStore(rdb *redis.Client) *Store {
	return &Store{rdb: rdb, ring: make([]time.Duration, 0, ringSize)}
}

func (s *Store) observe(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ring) < ringSize {
		s.ring = append(s.ring, d)
		return
	}
	s.ring[s.pos] = d
	s.pos = (s.pos + 1) % ringSize
}

// Get loads the active rules with one Redis round trip (hard 50ms cap).
// On any failure the caller should fail open and forward traffic untouched.
func (s *Store) Get(ctx context.Context) (Rules, time.Duration, error) {
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	raw, err := s.rdb.Get(cctx, rulesKey).Bytes()
	d := time.Since(start)
	if err == redis.Nil {
		s.observe(d)
		return DefaultRules(), d, nil
	}
	if err != nil {
		return DefaultRules(), d, err
	}
	s.observe(d)
	r := DefaultRules()
	if err := json.Unmarshal(raw, &r); err != nil {
		return DefaultRules(), d, err
	}
	return r, d, nil
}

func (s *Store) Set(ctx context.Context, r Rules) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, rulesKey, b, 0).Err()
}

// Count increments a counter without blocking the request path.
func (s *Store) Count(field string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		s.rdb.HIncrBy(ctx, statsKey, field, 1)
	}()
}

type Event struct {
	Time   string `json:"time"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

func (s *Store) Event(kind, path, detail string) {
	go func() {
		b, _ := json.Marshal(Event{Time: time.Now().Format("15:04:05.000"), Kind: kind, Path: path, Detail: detail})
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		pipe := s.rdb.Pipeline()
		pipe.LPush(ctx, eventsKey, b)
		pipe.LTrim(ctx, eventsKey, 0, 49)
		_, _ = pipe.Exec(ctx)
	}()
}

// Record is the common path: bump a counter and log a visible event.
func (s *Store) Record(kind, path, detail string) {
	s.Count(kind)
	s.Event(kind, path, detail)
}

func (s *Store) Counters(ctx context.Context) map[string]int64 {
	out := map[string]int64{"total": 0, "passed": 0, "rate_limited": 0, "delayed": 0, "sabotaged": 0}
	m, err := s.rdb.HGetAll(ctx, statsKey).Result()
	if err != nil {
		return out
	}
	for k, v := range m {
		n, _ := strconv.ParseInt(v, 10, 64)
		out[k] = n
	}
	return out
}

func (s *Store) Events(ctx context.Context) []json.RawMessage {
	items, err := s.rdb.LRange(ctx, eventsKey, 0, 29).Result()
	out := make([]json.RawMessage, 0, len(items))
	if err != nil {
		return out
	}
	for _, it := range items {
		out = append(out, json.RawMessage(it))
	}
	return out
}

// Latency summarises recent rule lookups in microseconds.
func (s *Store) Latency() map[string]int64 {
	s.mu.Lock()
	cp := make([]time.Duration, len(s.ring))
	copy(cp, s.ring)
	s.mu.Unlock()
	if len(cp) == 0 {
		return map[string]int64{"samples": 0, "last_us": 0, "p50_us": 0, "p95_us": 0, "max_us": 0}
	}
	last := cp[len(cp)-1]
	if len(s.ring) == ringSize {
		s.mu.Lock()
		last = s.ring[(s.pos+ringSize-1)%ringSize]
		s.mu.Unlock()
	}
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	at := func(p float64) int64 { return cp[int(float64(len(cp)-1)*p)].Microseconds() }
	return map[string]int64{
		"samples": int64(len(cp)), "last_us": last.Microseconds(),
		"p50_us": at(0.5), "p95_us": at(0.95), "max_us": cp[len(cp)-1].Microseconds(),
	}
}

func (s *Store) Reset(ctx context.Context) error {
	if err := s.rdb.Del(ctx, statsKey, eventsKey).Err(); err != nil {
		return err
	}
	return s.Set(ctx, DefaultRules())
}

func (s *Store) Ping(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	return s.rdb.Ping(cctx).Err() == nil
}
