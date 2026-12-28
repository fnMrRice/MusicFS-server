package downloadjobs_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/pluginsettings"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/playback/downloadjobs"
	"github.com/fnMrRice/MusicFS-server/src/playback/onlinecache"
	"github.com/fnMrRice/MusicFS-server/src/plugins/onlinehost"
)

// 每条曲目按顺序返回指定的冷却秒数，随后成功。测试只在调度器阻塞后读取调用记录。
type limitedSource struct {
	delays map[string][]int
	calls  []string
}

func (*limitedSource) DownloadBinding(context.Context, string, string) (onlinehost.DownloadBinding, error) {
	return onlinehost.DownloadBinding{ConfigRevision: "config"}, nil
}

func (*limitedSource) DownloadQualities(context.Context, string, string) (pluginproto.QualityOptions, error) {
	return pluginproto.QualityOptions{Options: []pluginsettings.Option{{Value: "standard", Label: "Standard"}}}, nil
}

func (s *limitedSource) ResolveDownload(_ context.Context, _, instance, external string, _ onlinehost.DownloadBinding) (library.Track, error) {
	id := instance + "/" + external
	s.calls = append(s.calls, id)
	if waits := s.delays[id]; len(waits) > 0 {
		s.delays[id] = waits[1:]
		return library.Track{}, &domain.Error{Code: "RATE_LIMITED", Message: "Try again later", RetryAfter: &waits[0]}
	}
	return library.Track{ID: id}, nil
}

func (*limitedSource) DownloadOnlineTrack(_ context.Context, _, id, quality string) (onlinecache.Version, error) {
	return onlinecache.Version{ID: id, Quality: quality}, nil
}

func (s *limitedSource) open(t *testing.T, dir string) *downloadjobs.Service {
	t.Helper()
	service, err := downloadjobs.Open(t.Context(), dir, s, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service
}

func submit(t *testing.T, service *downloadjobs.Service, instance string, tracks ...string) string {
	t.Helper()
	job, err := service.Submit(t.Context(), "admin", instance, "download-"+tracks[0], downloadjobs.Request{
		ExternalIDs: tracks, Quality: "standard",
	})
	if err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return job.ID
}

func (s *limitedSource) checkCalls(t *testing.T, expected ...string) {
	t.Helper()
	synctest.Wait()
	if !slices.Equal(s.calls, expected) {
		t.Fatalf("calls = %v, want %v", s.calls, expected)
	}
}

func TestDownloadCooldownIsolatedByInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &limitedSource{delays: map[string][]int{"a/first": {5}, "b/other": {2}}}
		service := source.open(t, t.TempDir())
		submit(t, service, "a", "first")
		submit(t, service, "a", "second")
		other := submit(t, service, "b", "other")
		source.checkCalls(t, "a/first", "b/other")
		time.Sleep(2 * time.Second)
		source.checkCalls(t, "a/first", "b/other", "b/other")
		if job, err := service.Get("admin", other); err != nil || job.State != "succeeded" {
			t.Fatalf("independent job did not finish: %+v, %v", job, err)
		}
		time.Sleep(3 * time.Second)
		source.checkCalls(t, "a/first", "b/other", "b/other", "a/first", "a/second")
	})
}

func TestDownloadRetryBudgetAndFinalCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &limitedSource{delays: map[string][]int{"a/x": {1, 1, 1}, "a/y": {1}}}
		service := source.open(t, t.TempDir())
		id := submit(t, service, "a", "x", "y")
		time.Sleep(2 * time.Second)
		source.checkCalls(t, "a/x", "a/x", "a/x")
		time.Sleep(2 * time.Second)
		source.checkCalls(t, "a/x", "a/x", "a/x", "a/y", "a/y")
		job, err := service.Get("admin", id)
		if err != nil || job.State != "partial" || job.Failed != 1 || job.Completed != 1 ||
			job.Items[0].Error == nil || job.Items[0].Error.Code != "RATE_LIMITED" {
			t.Fatalf("unexpected retry result: %+v, %v", job, err)
		}
	})
}

func TestDownloadLongCooldownAppliesToLaterJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &limitedSource{delays: map[string][]int{"a/limited": {61}}}
		service := source.open(t, t.TempDir())
		id := submit(t, service, "a", "limited")
		if job, err := service.Get("admin", id); err != nil || job.State != "failed" {
			t.Fatalf("long delay should end the item without retry: %+v, %v", job, err)
		}
		submit(t, service, "a", "later")
		time.Sleep(time.Minute)
		source.checkCalls(t, "a/limited")
		time.Sleep(time.Second)
		source.checkCalls(t, "a/limited", "a/later")
	})
}

func TestDownloadRestartDuringCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &limitedSource{delays: map[string][]int{"a/waiting": {60}}}
		dir := t.TempDir()
		service := source.open(t, dir)
		id := submit(t, service, "a", "done", "waiting")
		source.checkCalls(t, "a/done", "a/waiting")
		service.Close()
		// 重启仍只从已落盘的条目恢复，临时冷却没有写入回执。
		reopened := source.open(t, dir)
		source.checkCalls(t, "a/done", "a/waiting", "a/waiting")
		job, err := reopened.Get("admin", id)
		if err != nil || job.State != "succeeded" || job.Completed != 2 {
			t.Fatalf("unexpected restored result: %+v, %v", job, err)
		}
	})
}
