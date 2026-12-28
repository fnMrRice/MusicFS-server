//go:build windows

package resources_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/lifecycle"
	"golang.org/x/sys/windows"
	_ "modernc.org/sqlite"
)

func isGone(err error) bool { return os.IsNotExist(err) }

type resourceReport struct {
	MeasuredAt               time.Time         `json:"measuredAt"`
	Platform                 string            `json:"platform"`
	GoVersion                string            `json:"goVersion"`
	SQLiteVersion            string            `json:"sqliteVersion"`
	BinarySHA256             map[string]string `json:"binarySha256"`
	LogicalCPUs              int               `json:"logicalCPUs"`
	RootPID                  int               `json:"rootPid"`
	SampleIntervalMillis     int               `json:"sampleIntervalMs"`
	SyntheticFiles           int               `json:"syntheticFiles"`
	Cycles                   int               `json:"cycles"`
	IdleSeconds              float64           `json:"idleSeconds"`
	BytesPerFile             int               `json:"bytesPerFile"`
	HashBudgetBytesPerSecond int               `json:"hashBudgetBytesPerSecond"`
	CacheBudgetBytes         int               `json:"cacheBudgetBytes"`
	CompletedOutputBytes     int64             `json:"completedOutputBytes"`
	CompletedOutputSHA256    string            `json:"completedOutputSha256"`
	RetainedOutputBytes      int64             `json:"retainedOutputBytes"`
	Outcomes                 []outcome         `json:"outcomes"`
	Samples                  []sample          `json:"samples"`
	Errors                   []string          `json:"measurementErrors"`
}

func parseResourcePlan(rawCycles, rawIdle string) (int, time.Duration, error) {
	cycles, idle := 4, 35*time.Second
	if rawCycles != "" {
		n, err := strconv.Atoi(rawCycles)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, fmt.Errorf("MUSICFS_RESOURCE_CYCLES must be between 1 and 100")
		}
		cycles = n
	}
	if rawIdle != "" {
		d, err := time.ParseDuration(rawIdle)
		if err != nil || d < time.Second || d > time.Hour {
			return 0, 0, fmt.Errorf("MUSICFS_RESOURCE_IDLE must be a duration between 1s and 1h")
		}
		idle = d
	}
	return cycles, idle, nil
}

// 显式启用的资源测量只启动自有进程、使用临时合成音频，结果随测试设备变化。
func TestResourceBaselineActualServer(t *testing.T) {
	if os.Getenv("MUSICFS_RESOURCE_BASELINE") != "1" {
		t.Skip("set MUSICFS_RESOURCE_BASELINE=1 to measure actual server resources")
	}
	for _, name := range []string{"MUSICFS_FFMPEG", "MUSICFS_FFPROBE", "MUSICFS_FPCALC", "MUSICFS_RESOURCE_REPORT"} {
		if os.Getenv(name) == "" {
			t.Fatal("required environment variable missing:", name)
		}
	}
	cycles, idle, err := parseResourcePlan(os.Getenv("MUSICFS_RESOURCE_CYCLES"), os.Getenv("MUSICFS_RESOURCE_IDLE"))
	check(t, err)
	path, err := filepath.Abs(os.Getenv("MUSICFS_RESOURCE_REPORT"))
	check(t, err)
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	const batchSize = 8
	files := cycles * batchSize
	f := startServer(t, files, 4*time.Minute+time.Duration(cycles)*time.Minute+idle)
	t.Logf("measuring PID %d with %d synthetic sources for %d cycles", f.pid, files, cycles)
	c := login(t, f.base, f.token)
	var status lifecycle.Status
	check(t, c.request("GET", "/lifecycle", nil, "", &status))
	var lease lifecycle.Lease
	check(t, c.request("POST", "/lifecycle/leases", lifecycle.AcquireRequest{InstanceID: status.InstanceID, ClientID: "resource-baseline-client"}, "resource-baseline-lease", &lease))
	stopRenew, renewDone := make(chan struct{}), make(chan error, 1)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for sequence := int64(1); ; sequence++ {
			select {
			case <-stopRenew:
				renewDone <- nil
				return
			case <-ticker.C:
			}
			if err := c.request("POST", "/lifecycle/leases/"+lease.ID+"/renew", lifecycle.RenewRequest{InstanceID: status.InstanceID, Sequence: sequence}, "", nil); err != nil {
				renewDone <- err
				return
			}
		}
	}()
	defer func() {
		if stopRenew != nil {
			close(stopRenew)
			<-renewDone
		}
	}()
	tracks := scan(t, c, files)
	sort.Slice(tracks, func(i, j int) bool { return tracks[i].DisplayName < tracks[j].DisplayName })
	report := resourceReport{
		MeasuredAt: time.Now().UTC(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		GoVersion: runtime.Version(), LogicalCPUs: runtime.NumCPU(), BinarySHA256: f.binaries,
		RootPID: f.pid, SampleIntervalMillis: 200, SyntheticFiles: files, Cycles: cycles,
		IdleSeconds: idle.Seconds(), BytesPerFile: 44 + 180*48000*2,
		HashBudgetBytesPerSecond: 4 << 20, CacheBudgetBytes: 128 << 20,
	}
	m := newMonitor(f)
	monitorFinished := false
	defer func() {
		if !monitorFinished {
			m.finish()
		}
		// 保留异常前的采样记录，并明确标注未完成的实验。
		report.Samples, report.Errors = m.samples, m.errors
		if t.Failed() || !monitorFinished {
			report.Errors = append(report.Errors, "resource workload did not finish cleanly")
		}
		data, err := json.MarshalIndent(report, "", "  ")
		check(t, err)
		check(t, os.WriteFile(path, append(data, '\n'), 0600))
		t.Logf("resource report: %s; %d samples; %d cycles", path, len(report.Samples), len(report.Outcomes))
		if len(report.Errors) > 0 {
			t.Errorf("resource measurements incomplete: %v", report.Errors)
		}
	}()
	time.Sleep(3 * time.Second)
	db, err := sql.Open("sqlite", ":memory:")
	check(t, err)
	check(t, db.QueryRow("SELECT sqlite_version()").Scan(&report.SQLiteVersion))
	check(t, db.Close())
	first, err := processTree(uint32(f.pid))
	check(t, err)
	t.Logf("baseline: %+v", first)
	for cycle := 0; cycle < cycles; cycle++ {
		m.setPhase(fmt.Sprintf("load-%d", cycle+1))
		batch := tracks[cycle*batchSize : (cycle+1)*batchSize]
		jobs := queueWork(t, c, batch, cycle)
		consumers := startConsumers(t, c, batch, cycle)
		time.Sleep(3 * time.Second)
		m.setPhase(fmt.Sprintf("cancel-%d", cycle+1))
		result := cancelWork(t, c, jobs)
		result.StreamingBytes = stopConsumers(t, c, consumers)
		report.Outcomes = append(report.Outcomes, result)
		m.setPhase(fmt.Sprintf("settled-%d", cycle+1))
		time.Sleep(8 * time.Second)
		cache, err := directoryBytes(f.cache)
		check(t, err)
		if cache > int64(report.CacheBudgetBytes) {
			t.Fatalf("stopped playback exceeds cache budget: %d bytes", cache)
		}
		// 完整输出可驻留在预算内；取消后应收回所有未完成的表示。
		check(t, filepath.WalkDir(f.cache, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && filepath.Ext(path) == ".part" {
				return fmt.Errorf("partial representation was not reclaimed")
			}
			return nil
		}))
		processes, err := processTree(uint32(f.pid))
		check(t, err)
		// 本地音乐来源使用进程内 WASI，FFmpeg 和 fpcalc 只在工作期间运行。
		if len(processes) != 1 || processes[0].PID != uint32(f.pid) {
			t.Fatalf("unexpected remaining server process tree: %+v", processes)
		}
		assertSourceHandlesReleased(t, f.music)
		t.Logf("settled-%d: %d handles, %d threads, %v", cycle+1, processes[0].Handles, processes[0].Threads, processes[0].HandleTypes)
	}
	m.setPhase("complete-output")
	report.CompletedOutputBytes, report.CompletedOutputSHA256 = completeOutput(t, c, tracks[0].ID)
	retained, err := directoryBytes(filepath.Join(f.cache, "playback", "processed"))
	check(t, err)
	if retained < report.CompletedOutputBytes || retained > int64(report.CacheBudgetBytes) {
		t.Fatalf("complete output retention is outside its budget: %d", retained)
	}
	report.RetainedOutputBytes = retained
	m.setPhase(fmt.Sprintf("idle-%gs", idle.Seconds()))
	time.Sleep(idle)
	m.setPhase("draining")
	close(stopRenew)
	renewErr := <-renewDone
	stopRenew = nil
	check(t, renewErr)
	// 单独观察续租连接关闭后的服务进程。保留完整静置读数和随后两秒的对照样本。
	c.http.CloseIdleConnections()
	m.setPhase("drained")
	time.Sleep(2 * time.Second)
	m.finish()
	monitorFinished = true
	if len(m.samples) == 0 || m.samples[len(m.samples)-1].Phase != "drained" {
		t.Fatal("missing post-drain samples")
	}
	check(t, c.request("POST", "/lifecycle/leases/"+lease.ID+"/release", lifecycle.ReleaseRequest{InstanceID: status.InstanceID}, "", nil))
	select {
	case e := <-f.done:
		check(t, e)
	case <-time.After(10 * time.Second):
		t.Fatal("actual server did not stop cleanly")
	}
}

func assertSourceHandlesReleased(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	check(t, err)
	for _, entry := range entries {
		path, err := windows.UTF16PtrFromString(filepath.Join(directory, entry.Name()))
		check(t, err)
		// 独占打开合成文件，检测是否还有未释放的读取句柄。
		handle, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		check(t, err)
		check(t, windows.CloseHandle(handle))
	}
}
