package catalogload_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"slices"
	"sync"
	"testing"
	"time"
)

var (
	clients  = flag.Int("clients", 4, "Concurrent HTTP clients (1-128)")
	requests = flag.Int("requests", 24, "Total measured requests (at least one per client and route, up to 1000000)")
	mixed    = flag.Bool("mixed", false, "Include favorite writes and idempotent replays in the HTTP load")
	maxP95   = flag.Duration("max-p95", 0, "Optional per-route p95 limit, e.g. 500ms")
)

func (w *workload) check(ctx context.Context, p page) error {
	data, err := w.get(ctx, p.query)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, p.expected) {
		return errors.New("track page changed during catalog load")
	}
	return nil
}

func BenchmarkCatalogHTTP(b *testing.B) {
	w := newWorkload(b)
	for _, p := range w.pages {
		b.Run(p.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(p.expected)))
			for b.Loop() {
				if err := w.check(b.Context(), p); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// 使用最近秩法。样本已按时延升序排列。
func percentile(sorted []time.Duration, pct int) time.Duration {
	return sorted[(len(sorted)*pct-1)/100]
}

type route struct {
	name string
	run  func(int) error
}

func TestConcurrentCatalogHTTP(t *testing.T) {
	minRequests := 3
	if *mixed {
		minRequests++
	}
	if *clients < 1 || *clients > 128 || *requests < max(*clients, minRequests) || *requests > 1000000 || *maxP95 < 0 {
		t.Fatal("require 1-128 clients, one request per client and route, at most 1000000 requests and nonnegative max-p95")
	}
	w := newWorkload(t)
	ctx := t.Context()
	var routes []route
	for _, p := range w.pages {
		routes = append(routes, route{p.name, func(int) error { return w.check(ctx, p) }})
	}
	if *mixed {
		write, verify := w.favoriteWrites(t, *requests/(len(routes)+1))
		routes = append(routes, route{"favorite", write})
		defer verify()
	}
	measure(t, routes)
}

func measure(t *testing.T, routes []route) {
	// 每个请求有独立的结果槽，避免在计时路径上争抢统计锁。
	type sample struct {
		elapsed time.Duration
		err     error
	}
	samples := make([]sample, *requests)
	start := make(chan struct{})
	var workers, ready sync.WaitGroup
	ready.Add(*clients)
	for id := range *clients {
		workers.Go(func() {
			ready.Done()
			<-start
			for i := id; i < len(samples); i += *clients {
				before := time.Now()
				err := routes[i%len(routes)].run(i / len(routes))
				samples[i] = sample{time.Since(before), err}
			}
		})
	}
	ready.Wait()
	before := time.Now()
	close(start)
	workers.Wait()
	elapsed := time.Since(before)
	var failures int
	for index, p := range routes {
		timings := make([]time.Duration, 0, (len(samples)+len(routes)-1)/len(routes))
		var failed int
		var firstErr error
		for i := index; i < len(samples); i += len(routes) {
			s := samples[i]
			if s.err != nil {
				if firstErr == nil {
					firstErr = s.err
				}
				failed++
				continue
			}
			timings = append(timings, s.elapsed)
		}
		failures += failed
		if failed > 0 {
			t.Errorf("%s: %d failed requests, first error: %v", p.name, failed, firstErr)
		}
		if len(timings) == 0 {
			continue
		}
		slices.Sort(timings)
		p95 := percentile(timings, 95)
		t.Logf("route=%s ok=%d failed=%d p50=%s p95=%s p99=%s max=%s", p.name, len(timings), failed,
			percentile(timings, 50), p95, percentile(timings, 99), timings[len(timings)-1])
		if *maxP95 > 0 && p95 > *maxP95 {
			t.Errorf("%s: p95 %s exceeds %s", p.name, p95, *maxP95)
		}
	}
	t.Logf("tracks=%d clients=%d requests=%d failures=%d elapsed=%s successful_req/s=%.1f",
		*tracks, *clients, len(samples), failures, elapsed, float64(len(samples)-failures)/elapsed.Seconds())
}
