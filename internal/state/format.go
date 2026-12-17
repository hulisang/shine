package state

import (
	"fmt"
	"time"

	"shine/internal/config"
	"shine/internal/i18n"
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
func FormatRelativeTime(t time.Time, lang config.LanguageMode) string {
	if t.IsZero() {
		return i18n.T(lang, "从未", "Never")
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return i18n.T(lang, "刚刚", "just now")
	case d < time.Hour:
		return fmt.Sprintf(i18n.T(lang, "%d 分钟前", "%d min ago"), int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf(i18n.T(lang, "%d 小时前", "%d h ago"), int(d.Hours()))
	default:
		return t.Format("2006-01-02")
	}
}

// FormatExpire formats a subscription unix expiry timestamp.
func FormatExpire(unixSec int64, lang config.LanguageMode) string {
	if unixSec <= 0 {
		return i18n.T(lang, "长期有效", "No expiry")
	}
	t := time.Unix(unixSec, 0)
	if time.Now().After(t) {
		return i18n.T(lang, "已过期", "Expired")
	}
	return i18n.T(lang, "到期 ", "Expires ") + t.Format("2006-01-02")
}

// FormatDurationShort formats connection age concisely.
func FormatDurationShort(start time.Time, lang config.LanguageMode) string {
	if start.IsZero() {
		return "-"
	}
	d := max(time.Since(start), 0)
	if d < time.Minute {
		return fmt.Sprintf(i18n.T(lang, "%d秒", "%ds"), int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf(i18n.T(lang, "%d分%d秒", "%dm %ds"), int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf(i18n.T(lang, "%d时%d分", "%dh %dm"), int(d.Hours()), int(d.Minutes())%60)
}
