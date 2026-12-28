//go:build windows

package resources_test

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// 本实验单独运行，避免其他测试占用的线程干扰基线。不打开音乐库或启动编解码进程。
// 分两批占用 Go 工作线程，再逐线程打开并关闭文件与回环套接字，区分首次使用和重复使用。
func TestResourceRuntimeThreadHandles(t *testing.T) {
	if os.Getenv("MUSICFS_THREAD_BASELINE") != "1" {
		t.Skip("set MUSICFS_THREAD_BASELINE=1 to run the isolated thread control")
	}
	// 让控制线程保持不变，减少并发调度造成的额外线程变化。
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	socket := func() error {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
		return listener.Close()
	}
	check(t, socket())
	pid := uint32(os.Getpid())
	read := func() processSample {
		t.Helper()
		p, err := measureProcess(pid)
		check(t, err)
		check(t, measureHandles(&p))
		n, _ := runtime.ThreadCreateProfile(nil)
		p.Threads = uint32(n)
		return p
	}
	read()
	time.Sleep(time.Second)
	base := read()
	logChange := func(phase string, current processSample) {
		delta := map[string]int{}
		for kind, n := range current.HandleTypes {
			delta[kind] = int(n)
		}
		for kind, n := range base.HandleTypes {
			delta[kind] -= int(n)
			if delta[kind] == 0 {
				delete(delta, kind)
			}
		}
		t.Logf("phase=%s goThreads=%d handles=%d deltaThreads=%+d deltaHandles=%+d types=%v",
			phase, current.Threads, current.Handles, int(current.Threads)-int(base.Threads),
			int(current.Handles)-int(base.Handles), delta)
	}
	logChange("baseline", base)
	retire := os.Getenv("MUSICFS_THREAD_RETIRE") == "1"
	var calls []chan func() error
	ack := make(chan error)
	var ready, workers sync.WaitGroup
	stop := sync.OnceFunc(func() {
		for _, ch := range calls {
			close(ch)
		}
		workers.Wait()
	})
	defer stop()
	for _, label := range []string{"hold-16", "hold-32"} {
		ready.Add(16)
		for range 16 {
			ch := make(chan func() error)
			calls = append(calls, ch)
			workers.Go(func() {
				runtime.LockOSThread()
				// 退出对照组让绑定的 goroutine 直接返回，由运行时终止对应线程。
				if !retire {
					defer runtime.UnlockOSThread()
				}
				ready.Done()
				for fn := range ch {
					ack <- fn()
				}
			})
		}
		ready.Wait()
		time.Sleep(time.Second)
		logChange(label, read())
	}
	probe := func(label string, fn func() error) {
		t.Helper()
		for _, ch := range calls {
			ch <- fn
			check(t, <-ack)
		}
		logChange(label, read())
	}
	path := filepath.Join(t.TempDir(), "probe")
	check(t, os.WriteFile(path, []byte("test"), 0600))
	probe("file", func() error {
		_, err := os.ReadFile(path)
		return err
	})
	probe("socket", socket)
	probe("socket-again", socket)
	stop()
	time.Sleep(2 * time.Second)
	logChange("idle", read())
	if retire {
		// Go 在后续内存回收阶段清理已退出线程的内部对象，单独记录这一步的变化。
		runtime.GC()
		runtime.GC()
		logChange("retired-after-gc", read())
	}
}
