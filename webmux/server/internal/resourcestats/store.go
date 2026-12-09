package resourcestats

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
)

const RetentionDays = 45
const MaxPoints = 512
const metricPrefix = "webmux_host_"

type Window struct {
	Name           string
	Duration, Step time.Duration
}

func ParseWindow(name string) (Window, bool) {
	switch name {
	case "", "day":
		return Window{"day", 24 * time.Hour, 3 * time.Minute}, true
	case "week":
		return Window{"week", 7 * 24 * time.Hour, 30 * time.Minute}, true
	case "month":
		return Window{"month", 30 * 24 * time.Hour, 2 * time.Hour}, true
	}
	return Window{}, false
}

type StorageState struct {
	Engine        string `json:"engine"`
	Persistent    bool   `json:"persistent"`
	RetentionDays int    `json:"retention_days"`
	Error         string `json:"error,omitempty"`
}
type historyCache struct {
	value History
	at    time.Time
}
type resourceStore struct {
	db        *tsdb.DB
	querySlot chan struct{}
	cacheMu   sync.Mutex
	cache     map[string]historyCache
}

func openStore(home string, logger *slog.Logger) (*resourceStore, error) {
	directory := filepath.Join(home, "data", "resources")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("resource database must be a local private directory")
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	options := tsdb.DefaultOptions()
	options.RetentionDuration = int64(RetentionDays * 24 * time.Hour / time.Millisecond)
	options.MaxBytes = 512 * 1024 * 1024 // Block retention; WAL/active-head files are additional.
	options.WALSegmentSize = 8 * 1024 * 1024
	options.StripeSize = 256 // A bounded host collector has few series.
	options.WALReplayConcurrency = 1
	db, err := tsdb.Open(directory, logger, prometheus.NewRegistry(), options, nil)
	if err != nil {
		return nil, err
	}
	return &resourceStore{db: db, querySlot: make(chan struct{}, 1), cache: map[string]historyCache{}}, nil
}
func (s *resourceStore) write(ctx context.Context, sample Sample) error {
	appender := s.db.Appender(ctx)
	appendValue := func(metric, device string, value *float64) error {
		if value == nil {
			return nil
		}
		_, err := appender.Append(0, labels.FromStrings("__name__", metricPrefix+metric, "device", device), sample.At.UnixMilli(), *value)
		return err
	}
	var problem error
	for _, m := range []struct {
		name  string
		value *float64
	}{{"cpu_percent", sample.CPU}, {"memory_used_bytes", sample.MemoryUsed}, {"memory_total_bytes", sample.MemoryTotal}} {
		problem = errors.Join(problem, appendValue(m.name, "", m.value))
	}
	for _, group := range []struct {
		name    string
		devices []Device
	}{{"network", sample.Network}, {"io", sample.IO}} {
		for _, d := range group.devices {
			problem = errors.Join(problem, appendValue(group.name+"_read", d.Name, d.Read), appendValue(group.name+"_write", d.Name, d.Write))
		}
	}
	if problem != nil {
		_ = appender.Rollback()
		return problem
	}
	return appender.Commit()
}

type average struct {
	sum   float64
	count int
}

func (a *average) add(value float64) { a.sum += value; a.count++ }
func (a average) value() *float64 {
	if a.count == 0 {
		return nil
	}
	return number(a.sum / float64(a.count))
}

type deviceAverage struct{ read, write average }
type resourceBucket struct {
	at                           int64
	cpu, memoryUsed, memoryTotal average
	network, io                  map[string]*deviceAverage
}

func newHistory(window Window, now time.Time) History {
	return History{Range: window.Name, Start: now.Add(-window.Duration), End: now, IntervalSeconds: int(window.Step / time.Second), Capacity: MaxPoints, Samples: []Sample{}, Storage: StorageState{Engine: "prometheus-tsdb", RetentionDays: RetentionDays}}
}
func (s *resourceStore) query(ctx context.Context, window Window, now time.Time) (History, error) {
	cached := func() (History, bool) {
		s.cacheMu.Lock()
		defer s.cacheMu.Unlock()
		entry, ok := s.cache[window.Name]
		age := 15 * time.Second
		if window.Name == "week" {
			age = 30 * time.Second
		}
		if window.Name == "month" {
			age = time.Minute
		}
		return entry.value, ok && now.Sub(entry.at) >= 0 && now.Sub(entry.at) < age
	}
	if value, ok := cached(); ok {
		return value, nil
	}
	select {
	case s.querySlot <- struct{}{}:
		defer func() { <-s.querySlot }()
	case <-ctx.Done():
		return newHistory(window, now), ctx.Err()
	}
	if value, ok := cached(); ok {
		return value, nil
	}
	history := newHistory(window, now)
	query, err := s.db.Querier(history.Start.UnixMilli(), now.UnixMilli())
	if err != nil {
		return history, err
	}
	defer query.Close()
	matcher, err := labels.NewMatcher(labels.MatchRegexp, "__name__", metricPrefix+"(cpu_percent|memory_used_bytes|memory_total_bytes|network_read|network_write|io_read|io_write)")
	if err != nil {
		return history, err
	}
	series := query.Select(ctx, false, nil, matcher)
	buckets := map[int64]*resourceBucket{}
	seriesCount := 0
	for series.Next() {
		if err := ctx.Err(); err != nil {
			return history, err
		}
		seriesCount++
		if seriesCount > 4096 {
			return history, errors.New("resource history series limit exceeded")
		}
		item := series.At()
		metric := strings.TrimPrefix(item.Labels().Get("__name__"), metricPrefix)
		device := item.Labels().Get("device")
		iterator := item.Iterator(nil)
		count := 0
		for iterator.Next() == chunkenc.ValFloat {
			count++
			if count%256 == 0 {
				if err := ctx.Err(); err != nil {
					return history, err
				}
			}
			timestamp, value := iterator.At()
			if timestamp < history.Start.UnixMilli() || timestamp > now.UnixMilli() {
				continue
			}
			bucketID := timestamp / window.Step.Milliseconds()
			bucket := buckets[bucketID]
			if bucket == nil {
				bucket = &resourceBucket{network: map[string]*deviceAverage{}, io: map[string]*deviceAverage{}}
				buckets[bucketID] = bucket
			}
			if timestamp > bucket.at {
				bucket.at = timestamp
			}
			switch metric {
			case "cpu_percent":
				bucket.cpu.add(value)
			case "memory_used_bytes":
				bucket.memoryUsed.add(value)
			case "memory_total_bytes":
				bucket.memoryTotal.add(value)
			default:
				group := bucket.network
				if strings.HasPrefix(metric, "io_") {
					group = bucket.io
				}
				counters := group[device]
				if counters == nil {
					if len(group) >= MaxDevices {
						continue
					}
					counters = &deviceAverage{}
					group[device] = counters
				}
				if strings.HasSuffix(metric, "_read") {
					counters.read.add(value)
				} else {
					counters.write.add(value)
				}
			}
		}
		if err := iterator.Err(); err != nil {
			return history, err
		}
	}
	if err := series.Err(); err != nil {
		return history, err
	}
	keys := make([]int64, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, key := range keys {
		b := buckets[key]
		sample := Sample{At: time.UnixMilli(b.at).UTC(), CPU: b.cpu.value(), MemoryUsed: b.memoryUsed.value(), MemoryTotal: b.memoryTotal.value(), Network: []Device{}, IO: []Device{}}
		for _, group := range []struct {
			source map[string]*deviceAverage
			target *[]Device
		}{{b.network, &sample.Network}, {b.io, &sample.IO}} {
			names := make([]string, 0, len(group.source))
			for name := range group.source {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				d := group.source[name]
				*group.target = append(*group.target, Device{Name: name, Read: d.read.value(), Write: d.write.value()})
			}
		}
		history.Samples = append(history.Samples, sample)
	}
	if len(history.Samples) > MaxPoints {
		return history, errors.New("resource history point limit exceeded")
	}
	history.Storage.Persistent = true
	s.cacheMu.Lock()
	s.cache[window.Name] = historyCache{value: history, at: now}
	s.cacheMu.Unlock()
	return history, nil
}
