// Package meminfo reads the one number the manager and the node both want out of
// /proc-style output: a value in kilobytes.
package meminfo

import (
	"strconv"
	"strings"
)

// KiloBytes parses a line like "VmRSS:\t  123456 kB" and returns it in MiB.
func KiloBytes(line string) float64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	value, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0
	}
	return value / 1024
}
