//go:build linux

package checker

import (
	"context"
	"encoding/json"
	"groupmanager/internal/model"
	"os"
	"runtime"
	"sort"
	"syscall"
	"testing"
	"time"
)

// This opt-in measurement records a baseline, not an asserted product SLO.
func TestMeasuredBaseline(t *testing.T) {
	if os.Getenv("TGM_CHECKER_BASELINE") != "1" {
		t.Skip("opt-in measured baseline")
	}
	const samples = 50000
	e := engineFor(t, benchmarkPolicy(100))
	m := messageFixture()
	m.Text = "A routine group discussion message with no blocked content."
	latencies := make([]int64, samples)
	for i := 0; i < 1000; i++ {
		e.Evaluate(context.Background(), m)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var cpuBefore, cpuAfter syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &cpuBefore)
	start := time.Now()
	for i := range latencies {
		t0 := time.Now()
		d, err := e.Evaluate(context.Background(), m)
		latencies[i] = time.Since(t0).Nanoseconds()
		if err != nil || d.Action != "ALLOW" {
			t.Fatal(d, err)
		}
	}
	elapsed := time.Since(start)
	syscall.Getrusage(syscall.RUSAGE_SELF, &cpuAfter)
	runtime.ReadMemStats(&after)
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	cpu := func(r syscall.Rusage) float64 {
		return float64(r.Utime.Sec+r.Stime.Sec) + float64(r.Utime.Usec+r.Stime.Usec)/1e6
	}
	result := map[string]any{"samples": samples, "go_version": runtime.Version(), "goarch": runtime.GOARCH, "logical_cpus": runtime.NumCPU(), "filters": 100, "active_content_locks": 6, "message_bytes": len(m.Text), "p50_ns": latencies[samples/2], "p95_ns": latencies[samples*95/100], "p99_ns": latencies[samples*99/100], "throughput_per_second": float64(samples) / elapsed.Seconds(), "elapsed_seconds": elapsed.Seconds(), "process_cpu_seconds": cpu(cpuAfter) - cpu(cpuBefore), "allocated_bytes_per_op": float64(after.TotalAlloc-before.TotalAlloc) / samples, "allocations_per_op": float64(after.Mallocs-before.Mallocs) / samples, "heap_inuse_bytes": after.HeapInuse, "memory_sys_bytes": after.Sys, "measurement": "Synthetic in-memory ordinary-message checker path; excludes durable inbox, Telegram, Redis counters and queueing; per-call timing includes clock overhead. No numeric target specified."}
	encoded, _ := json.Marshal(result)
	t.Logf("CHECKER_BASELINE_JSON=%s", encoded)
}

func TestSnapshotMemoryBaseline(t *testing.T) {
	if os.Getenv("TGM_CHECKER_BASELINE") != "1" {
		t.Skip("opt-in measured memory baseline")
	}
	var measurements []map[string]any
	for _, groups := range []int{1, 100, 500} {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		registry := NewRegistry()
		p := benchmarkPolicy(100)
		for user := int64(1); user <= 100; user++ {
			p.Members[user] = model.Member{Role: "REGULAR"}
		}
		started := time.Now()
		for group := 1; group <= groups; group++ {
			p.ChatID = -int64(group)
			registry.Activate(build(t, p))
		}
		elapsed := time.Since(started)
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(registry)
		delta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		measurements = append(measurements, map[string]any{"groups": groups, "members_per_group": 100, "filters_per_group": 100, "heap_alloc_delta_bytes": delta, "heap_alloc_delta_bytes_per_group": float64(delta) / float64(groups), "compile_elapsed_seconds": elapsed.Seconds()})
	}
	out, _ := json.Marshal(map[string]any{"measurements": measurements, "note": "Synthetic resident snapshots after GC; includes policy maps and compiled matchers, no active inbox/network. Small samples include measurement noise; no capacity target."})
	t.Logf("CHECKER_MEMORY_JSON=%s", out)
}
