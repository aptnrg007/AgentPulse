//go:build perf

package privacy

import (
	"os"
	"strconv"
	"testing"
)

// TestScanSpeed holds the target of under 5 ms to scan 256 KB.
// AGENTPULSE_PERF_SCAN_MS loosens it on slow or shared machines.
func TestScanSpeed(t *testing.T) {
	max := 5
	if v := os.Getenv("AGENTPULSE_PERF_SCAN_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		max = n
	}
	result := testing.Benchmark(BenchmarkScan256KB)
	t.Logf("%v per 256 KB", result.NsPerOp())
	if got := result.NsPerOp(); got > int64(max)*1e6 {
		t.Errorf("%.1f ms is over %d ms", float64(got)/1e6, max)
	}
}
