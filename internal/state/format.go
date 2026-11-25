package state

import (
	"fmt"
	"time"
)

// FormatBytes formats a byte count into a concise human-readable string (e.g. "12.4 MB").
func FormatBytes(b int64) string {
	if b < 0 {
		b = 0
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
		tb = gb * 1024.0
	)
	fb := float64(b)
	switch {
	case fb >= tb:
		return fmt.Sprintf("%.2f TB", fb/tb)
	case fb >= gb:
		return fmt.Sprintf("%.2f GB", fb/gb)
	case fb >= mb:
		return fmt.Sprintf("%.1f MB", fb/mb)
	case fb >= kb:
		return fmt.Sprintf("%.1f KB", fb/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// FormatSpeed formats bytes/sec as e.g. "1.4 MB/s" or "0 B/s".
func FormatSpeed(bps int64) string {
	return FormatBytes(bps) + "/s"
}

// FormatRelativeTime formats a past timestamp concisely.
func FormatRelativeTime(t time.Time) string {
	if t.IsZero() {
		return "Never"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "Just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("2006-01-02")
	}
}

// FormatExpire formats a subscription unix expiry timestamp.
func FormatExpire(unixSec int64) string {
	if unixSec <= 0 {
		return "No expiry"
	}
	t := time.Unix(unixSec, 0)
	if time.Now().After(t) {
		return "Expired"
	}
	return "Exp " + t.Format("2006-01-02")
}

// FormatDurationShort formats connection age concisely.
func FormatDurationShort(start time.Time) string {
	if start.IsZero() {
		return "-"
	}
	d := time.Since(start)
	if d < 0 {
		return "0s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
}
