//go:build windows

package resources_test

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestResourceDropsMixedSamplesButRetainsErrors(t *testing.T) {
	m := &monitor{phase: "idle-10s"}
	m.record(sample{Phase: "idle-10s"})
	m.setPhase("draining")
	m.record(sample{Phase: "idle-10s"}, errors.New("incomplete TCP table"))
	m.setPhase("drained")
	m.record(sample{Phase: "drained"})
	if len(m.samples) != 2 || m.samples[0].Phase != "idle-10s" || m.samples[1].Phase != "drained" {
		t.Fatalf("unexpected samples: %+v", m.samples)
	}
	if len(m.errors) != 1 || m.errors[0] != "incomplete TCP table" {
		t.Fatalf("unexpected measurement errors: %v", m.errors)
	}
}

func TestResourcePlan(t *testing.T) {
	for _, tc := range []struct {
		cycles, idle string
		wantCycles   int
		wantIdle     time.Duration
	}{
		{"", "", 4, 35 * time.Second},
		{"40", "90s", 40, 90 * time.Second},
		{"1", "1s", 1, time.Second},
		{"100", "1h", 100, time.Hour},
	} {
		cycles, idle, err := parseResourcePlan(tc.cycles, tc.idle)
		if err != nil || cycles != tc.wantCycles || idle != tc.wantIdle {
			t.Fatalf("plan for %q, %q: got %d, %v, %v", tc.cycles, tc.idle, cycles, idle, err)
		}
	}
	for _, tc := range [][2]string{{"0", ""}, {"101", ""}, {"1.5", ""}, {"", "90"}, {"", "500ms"}, {"", "61m"}} {
		if _, _, err := parseResourcePlan(tc[0], tc[1]); err == nil {
			t.Fatalf("accepted invalid resource plan: %q", tc)
		}
	}
}

func TestResourceProcessTreeRejectsReusedParentPID(t *testing.T) {
	start := time.Now()
	input := map[uint32]processSample{
		1: {PID: 1, CreatedAt: start},
		2: {PID: 2, ParentPID: 1, CreatedAt: start.Add(time.Second)},
		3: {PID: 3, ParentPID: 2, CreatedAt: start.Add(-time.Hour)},
		4: {PID: 4, ParentPID: 3, CreatedAt: start.Add(2 * time.Second)},
		5: {PID: 5, ParentPID: 2, CreatedAt: start.Add(2 * time.Second)},
	}
	actual := verifiedTree(1, input)
	if len(actual) != 3 {
		t.Fatalf("included an unrelated orphan: %+v", actual)
	}
	for _, process := range actual {
		if process.PID == 3 || process.PID == 4 {
			t.Fatal("reused PID was treated as a parent")
		}
	}
}

func TestResourceOnlyRetiredChildrenMaySkipMeasurementErrors(t *testing.T) {
	p, err := measureProcess(uint32(os.Getpid()))
	check(t, err)
	other := p.PID + 1
	if retiredChild(other, p) || retiredChild(other, processSample{PID: p.PID}) {
		t.Fatal("live child measurement errors were ignored")
	}
	p.CreatedAt = p.CreatedAt.Add(-time.Second)
	if !retiredChild(other, p) {
		t.Fatal("reused child PID was retained")
	}
	if retiredChild(p.PID, p) {
		t.Fatal("root process measurement errors were ignored")
	}
	// 启动当前测试程序的空子进程，待其退出后验证枚举与采样之间的竞态。
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")
	check(t, cmd.Run())
	child := processSample{PID: uint32(cmd.Process.Pid)}
	if !retiredChild(p.PID, child) {
		t.Fatal("terminated child process was retained")
	}
}
