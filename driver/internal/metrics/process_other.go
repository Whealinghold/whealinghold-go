//go:build !unix

package metrics

func procStats() (fds int, rss int64, cpu float64) { return -1, -1, -1 }
