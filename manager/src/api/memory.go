package api

import (
	"os"
	"strconv"
	"strings"
)

// MemoryInfo is host memory in MiB. The manager and every game live on the same machine in
// the one-container deployment, so this is the figure a reader needs before starting a world.
type MemoryInfo struct {
	TotalMiB     float64 `json:"total_mib"`
	UsedMiB      float64 `json:"used_mib"`
	AvailableMiB float64 `json:"available_mib"`
	FreeMiB      float64 `json:"free_mib"`
	Percent      float64 `json:"percent"`
}

func hostMemory() MemoryInfo {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return MemoryInfo{}
	}
	values := map[string]float64{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		values[key] = value / 1024
	}

	total := values["MemTotal"]
	available := values["MemAvailable"]
	if available == 0 {
		available = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	used := total - available
	if used < 0 {
		used = 0
	}
	percent := 0.0
	if total > 0 {
		percent = used / total * 100
	}
	return MemoryInfo{
		TotalMiB:     total,
		UsedMiB:      used,
		AvailableMiB: available,
		FreeMiB:      values["MemFree"],
		Percent:      percent,
	}
}
