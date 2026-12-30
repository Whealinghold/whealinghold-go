//go:build unix

package metrics

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procStats reads what the Go runtime does not tell: open fds, resident memory, CPU time.
// A figure it cannot read is -1.
func procStats() (fds int, rss int64, cpu float64) {
	fds, rss, cpu = -1, -1, -1
	if d, err := os.ReadDir("/proc/self/fd"); err == nil {
		fds = len(d)
	}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if p, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				rss = p * int64(os.Getpagesize())
			}
		}
	}
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		cpu = float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
	}
	return
}
