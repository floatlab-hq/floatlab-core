package stats

import "testing"

func TestHostSamples(t *testing.T) {
	cpu := "cpu 12 0 1 390\ncpu0 2 0 0 125\ncpu1 10 0 1 265\ncpu2 0 0 0 invalid\nintr 100"
	memory := "MemTotal: 4096 kB\nMemFree: 1024 kB\nMemAvailable: 3072 kB"
	want := "node_cpu_seconds_total{node_id=\"node-1\",cpu=\"0\",mode=\"idle\"} 1.25\n" +
		"node_cpu_seconds_total{node_id=\"node-1\",cpu=\"1\",mode=\"idle\"} 2.65\n" +
		"node_memory_MemTotal_bytes{node_id=\"node-1\"} 4194304\n" +
		"node_memory_MemAvailable_bytes{node_id=\"node-1\"} 3145728\n"
	if got := hostSamples("node-1", cpu, memory); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
