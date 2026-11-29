package stats

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ForwardHost publishes Linux CPU and memory samples until ctx is cancelled.
func (c *Client) ForwardHost(ctx context.Context, nodeID string, reportError func(error)) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sampleCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		err := c.sampleHost(sampleCtx, nodeID)
		cancel()
		if err != nil && ctx.Err() == nil {
			reportError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Client) sampleHost(ctx context.Context, nodeID string) error {
	cpu, err := os.ReadFile("/proc/stat")
	if err != nil {
		return err
	}
	memory, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return err
	}
	return c.ImportPrometheus(ctx, hostSamples(nodeID, string(cpu), string(memory)))
}

func hostSamples(nodeID, cpu, memory string) string {
	var body strings.Builder
	for _, line := range strings.Split(cpu, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		core, err := strconv.ParseUint(strings.TrimPrefix(fields[0], "cpu"), 10, 32)
		if err != nil {
			continue // Skip the aggregate CPU line.
		}
		idle, err := strconv.ParseUint(fields[4], 10, 64)
		if err == nil {
			// Linux exports /proc/stat CPU time in USER_HZ (100 on appliance architectures).
			fmt.Fprintf(&body, "node_cpu_seconds_total{node_id=%q,cpu=%q,mode=\"idle\"} %.2f\n", nodeID, strconv.FormatUint(core, 10), float64(idle)/100)
		}
	}
	for _, line := range strings.Split(memory, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		name := strings.TrimSuffix(fields[0], ":")
		if name != "MemTotal" && name != "MemAvailable" {
			continue
		}
		kib, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			fmt.Fprintf(&body, "node_memory_%s_bytes{node_id=%q} %d\n", name, nodeID, kib*1024)
		}
	}
	return body.String()
}
