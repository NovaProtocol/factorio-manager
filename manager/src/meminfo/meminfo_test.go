package meminfo

import "testing"

func TestKiloBytes(t *testing.T) {
	cases := []struct {
		line string
		want float64
	}{
		{"VmRSS:\t  1024 kB", 1},
		{"VmRSS:\t  2097152 kB", 2048},
		{"VmRSS:", 0},
		{"", 0},
		{"VmRSS:\t notanumber kB", 0},
	}
	for _, c := range cases {
		if got := KiloBytes(c.line); got != c.want {
			t.Errorf("KiloBytes(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}
