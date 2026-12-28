package jobs_test

import (
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/src/library/jobs"
)

// 只模拟存储的排队及领取，实际调度、执行检查和结果持久化均经 Service。
type scanQueue struct {
	finishRepository
	pending []string
}

func (r *scanQueue) Enqueue(_ context.Context, _, _ string, _ pluginproto.ScanPlan, key string) (jobs.Job, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = append(r.pending, key)
	return jobs.Job{ID: key, Status: "queued"}, false, nil
}

func (r *scanQueue) Claim(context.Context) (jobs.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.claims++
	if len(r.pending) == 0 {
		return jobs.Job{}, sql.ErrNoRows
	}
	r.job = jobs.Job{ID: r.pending[0], Owner: "admin", Kind: "scan-full", Status: "running", Generation: 1}
	r.pending = r.pending[1:]
	return r.job, nil
}

func TestScanSchedulerDrainsBacklogAndWakesOnSubmit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &scanQueue{pending: []string{"first", "second", "third"}}
		service := jobs.New(repo)
		var handled []string
		service.Register("scan-full", func(_ context.Context, job jobs.Job) (int, error) {
			handled = append(handled, job.ID)
			return 1, nil
		})
		if err := service.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer service.Close()
		// Wait 不推进虚拟时钟，保证积压任务之间没有定时等待。
		check := func(want ...string) {
			t.Helper()
			synctest.Wait()
			if !slices.Equal(handled, want) || repo.finishes != len(want) {
				t.Fatalf("handled %v, finished %d, want %v", handled, repo.finishes, want)
			}
		}
		check("first", "second", "third")
		if _, _, err := service.Submit(t.Context(), "admin", "local", pluginproto.ScanPlan{}, "submitted"); err != nil {
			t.Fatal(err)
		}
		check("first", "second", "third", "submitted")

		// 模拟重试到期或解除暂停，只有存储知道状态变化。
		_, _, _ = repo.Enqueue(t.Context(), "admin", "local", pluginproto.ScanPlan{}, "resumed")
		time.Sleep(100 * time.Millisecond)
		check("first", "second", "third", "submitted", "resumed")
	})
}

func TestScanSchedulerCloseFinishesOnlyCurrentJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &scanQueue{pending: []string{"first", "second"}}
		service := jobs.New(repo)
		service.Register("scan-full", func(ctx context.Context, _ jobs.Job) (int, error) {
			<-ctx.Done()
			return 0, ctx.Err()
		})
		if err := service.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		service.Close()
		if repo.claims != 1 || repo.finishes != 1 || !slices.Equal(repo.pending, []string{"second"}) {
			t.Fatalf("claims %d, finishes %d, remaining %v", repo.claims, repo.finishes, repo.pending)
		}
	})
}

func BenchmarkScanSchedulerBacklog(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(previous)
	const batch = 16
	b.ReportAllocs()
	for b.Loop() {
		repo := &scanQueue{}
		service := jobs.New(repo)
		done := make(chan struct{})
		handled := 0
		service.Register("scan-full", func(context.Context, jobs.Job) (int, error) {
			handled++
			if handled == batch {
				close(done)
			}
			return 1, nil
		})
		for i := range batch {
			if _, _, err := service.Submit(b.Context(), "admin", "local", pluginproto.ScanPlan{}, "backlog-"+strconv.Itoa(i)); err != nil {
				b.Fatal(err)
			}
		}
		if err := service.Start(b.Context()); err != nil {
			b.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			service.Close()
			b.Fatalf("scheduler stalled after %d jobs: %v", repo.finishes, service.Err())
		}
		service.Close()
		if repo.finishes != batch || service.Err() != nil {
			b.Fatalf("finished %d jobs, error %v", repo.finishes, service.Err())
		}
	}
	b.ReportMetric(float64(b.N*batch)/b.Elapsed().Seconds(), "jobs/s")
}
