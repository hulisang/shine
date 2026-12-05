package ui

import "github.com/vivaui/viva/gfx"

func strokeIcon(cmds ...gfx.PathCommand) gfx.Icon {
	return gfx.Icon{
		ViewBox:  24,
		Stroke:   2,
		Cap:      gfx.CapRound,
		Join:     gfx.JoinRound,
		Commands: cmds,
	}
}

var (
	IconSparkle = strokeIcon(
		gfx.MoveTo(12, 2), gfx.LineTo(14.8, 9.2), gfx.LineTo(22, 12),
		gfx.LineTo(14.8, 14.8), gfx.LineTo(12, 22), gfx.LineTo(9.2, 14.8),
		gfx.LineTo(2, 12), gfx.LineTo(9.2, 9.2), gfx.ClosePath(),
	)

	IconGlobe = strokeIcon(
		gfx.MoveTo(12, 2),
		gfx.CubicTo(17.52, 2, 22, 6.48, 22, 12),
		gfx.CubicTo(22, 17.52, 17.52, 22, 12, 22),
		gfx.CubicTo(6.48, 22, 2, 17.52, 2, 12),
		gfx.CubicTo(2, 6.48, 6.48, 2, 12, 2),
		gfx.MoveTo(2, 12), gfx.LineTo(22, 12),
		gfx.MoveTo(12, 2),
		gfx.CubicTo(14.5, 5, 16, 8.5, 16, 12),
		gfx.CubicTo(16, 15.5, 14.5, 19, 12, 22),
		gfx.CubicTo(9.5, 19, 8, 15.5, 8, 12),
		gfx.CubicTo(8, 8.5, 9.5, 5, 12, 2),
	)

	IconProxy = strokeIcon(
		gfx.MoveTo(4, 17), gfx.LineTo(10, 11), gfx.LineTo(4, 5),
		gfx.MoveTo(12, 19), gfx.LineTo(20, 19),
		gfx.MoveTo(12, 12), gfx.LineTo(20, 12),
		gfx.MoveTo(12, 5), gfx.LineTo(20, 5),
	)

	IconProfiles = strokeIcon(
		gfx.MoveTo(6, 2), gfx.LineTo(14, 2), gfx.LineTo(20, 8), gfx.LineTo(20, 22), gfx.LineTo(6, 22), gfx.ClosePath(),
		gfx.MoveTo(14, 2), gfx.LineTo(14, 8), gfx.LineTo(20, 8),
		gfx.MoveTo(9, 13), gfx.LineTo(17, 13),
		gfx.MoveTo(9, 17), gfx.LineTo(15, 17),
	)

	IconRules = strokeIcon(
		gfx.MoveTo(3, 6), gfx.LineTo(21, 6),
		gfx.MoveTo(6, 12), gfx.LineTo(18, 12),
		gfx.MoveTo(10, 18), gfx.LineTo(14, 18),
	)

	IconActivity = strokeIcon(
		gfx.MoveTo(2, 12), gfx.LineTo(6, 12), gfx.LineTo(9, 4),
		gfx.LineTo(15, 20), gfx.LineTo(18, 12), gfx.LineTo(22, 12),
	)

	IconLogs = strokeIcon(
		gfx.MoveTo(4, 5), gfx.LineTo(20, 5), gfx.LineTo(20, 19), gfx.LineTo(4, 19), gfx.ClosePath(),
		gfx.MoveTo(8, 10), gfx.LineTo(11, 12.5), gfx.LineTo(8, 15),
		gfx.MoveTo(13, 15), gfx.LineTo(17, 15),
	)

	IconCore = strokeIcon(
		gfx.MoveTo(6, 6), gfx.LineTo(18, 6), gfx.LineTo(18, 18), gfx.LineTo(6, 18), gfx.ClosePath(),
		gfx.MoveTo(9, 2), gfx.LineTo(9, 6),
		gfx.MoveTo(15, 2), gfx.LineTo(15, 6),
		gfx.MoveTo(9, 18), gfx.LineTo(9, 22),
		gfx.MoveTo(15, 18), gfx.LineTo(15, 22),
		gfx.MoveTo(2, 9), gfx.LineTo(6, 9),
		gfx.MoveTo(2, 15), gfx.LineTo(6, 15),
		gfx.MoveTo(18, 9), gfx.LineTo(22, 9),
		gfx.MoveTo(18, 15), gfx.LineTo(22, 15),
	)

	IconSettings = strokeIcon(
		gfx.MoveTo(12, 8),
		gfx.CubicTo(14.21, 8, 16, 9.79, 16, 12),
		gfx.CubicTo(16, 14.21, 14.21, 16, 12, 16),
		gfx.CubicTo(9.79, 16, 8, 14.21, 8, 12),
		gfx.CubicTo(8, 9.79, 9.79, 8, 12, 8),
		gfx.MoveTo(12, 2), gfx.LineTo(12, 5),
		gfx.MoveTo(12, 19), gfx.LineTo(12, 22),
		gfx.MoveTo(2, 12), gfx.LineTo(5, 12),
		gfx.MoveTo(19, 12), gfx.LineTo(22, 12),
		gfx.MoveTo(4.9, 4.9), gfx.LineTo(7.1, 7.1),
		gfx.MoveTo(16.9, 16.9), gfx.LineTo(19.1, 19.1),
		gfx.MoveTo(19.1, 4.9), gfx.LineTo(16.9, 7.1),
		gfx.MoveTo(7.1, 16.9), gfx.LineTo(4.9, 19.1),
	)

	IconZap = strokeIcon(
		gfx.MoveTo(13, 2), gfx.LineTo(4, 14), gfx.LineTo(11, 14),
		gfx.LineTo(10, 22), gfx.LineTo(20, 10), gfx.LineTo(13, 10), gfx.ClosePath(),
	)

	IconRefresh = strokeIcon(
		gfx.MoveTo(20, 11),
		gfx.CubicTo(19.5, 6.5, 15.8, 3.5, 11.4, 3.8),
		gfx.CubicTo(7.2, 4.1, 4, 7.6, 4, 12),
		gfx.CubicTo(4, 16.4, 7.6, 20, 12, 20),
		gfx.CubicTo(15.2, 20, 18, 18.1, 19.3, 15.3),
		gfx.MoveTo(20, 4), gfx.LineTo(20, 11), gfx.LineTo(13, 11),
	)

	IconSearch = strokeIcon(
		gfx.MoveTo(11, 4),
		gfx.CubicTo(14.87, 4, 18, 7.13, 18, 11),
		gfx.CubicTo(18, 14.87, 14.87, 18, 11, 18),
		gfx.CubicTo(7.13, 18, 4, 14.87, 4, 11),
		gfx.CubicTo(4, 7.13, 7.13, 4, 11, 4),
		gfx.MoveTo(16.5, 16.5), gfx.LineTo(21, 21),
	)

	IconPlus = strokeIcon(
		gfx.MoveTo(12, 5), gfx.LineTo(12, 19),
		gfx.MoveTo(5, 12), gfx.LineTo(19, 12),
	)

	IconTrash = strokeIcon(
		gfx.MoveTo(3, 6), gfx.LineTo(21, 6),
		gfx.MoveTo(8, 6), gfx.LineTo(8, 4), gfx.LineTo(16, 4), gfx.LineTo(16, 6),
		gfx.MoveTo(6, 6), gfx.LineTo(7, 20), gfx.LineTo(17, 20), gfx.LineTo(18, 6),
	)

	IconClose = strokeIcon(
		gfx.MoveTo(6, 6), gfx.LineTo(18, 18),
		gfx.MoveTo(18, 6), gfx.LineTo(6, 18),
	)

	IconSun = strokeIcon(
		gfx.MoveTo(12, 8),
		gfx.CubicTo(14.2, 8, 16, 9.8, 16, 12),
		gfx.CubicTo(16, 14.2, 14.2, 16, 12, 16),
		gfx.CubicTo(9.8, 16, 8, 14.2, 8, 12),
		gfx.CubicTo(8, 9.8, 9.8, 8, 12, 8),
		gfx.MoveTo(12, 2), gfx.LineTo(12, 4),
		gfx.MoveTo(12, 20), gfx.LineTo(12, 22),
		gfx.MoveTo(2, 12), gfx.LineTo(4, 12),
		gfx.MoveTo(20, 12), gfx.LineTo(22, 12),
	)

	IconMoon = strokeIcon(
		gfx.MoveTo(20, 14.5),
		gfx.CubicTo(18.7, 15.1, 17.2, 15.3, 15.6, 15),
		gfx.CubicTo(12.2, 14.4, 9.6, 11.8, 9, 8.4),
		gfx.CubicTo(8.7, 6.8, 8.9, 5.3, 9.5, 4),
		gfx.CubicTo(5.6, 5.1, 3, 8.8, 3.6, 13.1),
		gfx.CubicTo(4.2, 17.6, 8.1, 20.8, 12.6, 20.5),
		gfx.CubicTo(16.1, 20.2, 18.9, 17.8, 20, 14.5),
	)

	IconChevronDown = strokeIcon(
		gfx.MoveTo(6, 9), gfx.LineTo(12, 15), gfx.LineTo(18, 9),
	)

	IconChevronRight = strokeIcon(
		gfx.MoveTo(9, 6), gfx.LineTo(15, 12), gfx.LineTo(9, 18),
	)

	IconShield = strokeIcon(
		gfx.MoveTo(12, 3),
		gfx.LineTo(19, 6),
		gfx.LineTo(19, 11.5),
		gfx.CubicTo(19, 16, 16, 19.5, 12, 21),
		gfx.CubicTo(8, 19.5, 5, 16, 5, 11.5),
		gfx.LineTo(5, 6),
		gfx.ClosePath(),
	)

	IconDNS = strokeIcon(
		gfx.MoveTo(4, 5), gfx.LineTo(20, 5), gfx.LineTo(20, 10), gfx.LineTo(4, 10), gfx.ClosePath(),
		gfx.MoveTo(4, 14), gfx.LineTo(20, 14), gfx.LineTo(20, 19), gfx.LineTo(4, 19), gfx.ClosePath(),
		gfx.MoveTo(8, 7.5), gfx.LineTo(8.5, 7.5),
		gfx.MoveTo(8, 16.5), gfx.LineTo(8.5, 16.5),
	)

	IconSniffer = strokeIcon(
		gfx.MoveTo(2, 12),
		gfx.CubicTo(5, 6.5, 8.5, 5, 12, 5),
		gfx.CubicTo(15.5, 5, 19, 6.5, 22, 12),
		gfx.CubicTo(19, 17.5, 15.5, 19, 12, 19),
		gfx.CubicTo(8.5, 19, 5, 17.5, 2, 12),
		gfx.MoveTo(12, 9),
		gfx.CubicTo(13.66, 9, 15, 10.34, 15, 12),
		gfx.CubicTo(15, 13.66, 13.66, 15, 12, 15),
		gfx.CubicTo(10.34, 15, 9, 13.66, 9, 12),
		gfx.CubicTo(9, 10.34, 10.34, 9, 12, 9),
	)

	IconLocate = strokeIcon(
		gfx.MoveTo(12, 5),
		gfx.CubicTo(15.87, 5, 19, 8.13, 19, 12),
		gfx.CubicTo(19, 15.87, 15.87, 19, 12, 19),
		gfx.CubicTo(8.13, 19, 5, 15.87, 5, 12),
		gfx.CubicTo(5, 8.13, 8.13, 5, 12, 5),
		gfx.MoveTo(12, 2), gfx.LineTo(12, 5),
		gfx.MoveTo(12, 19), gfx.LineTo(12, 22),
		gfx.MoveTo(2, 12), gfx.LineTo(5, 12),
		gfx.MoveTo(19, 12), gfx.LineTo(22, 12),
	)

	IconUpload = strokeIcon(
		gfx.MoveTo(12, 16), gfx.LineTo(12, 4),
		gfx.MoveTo(7, 9), gfx.LineTo(12, 4), gfx.LineTo(17, 9),
		gfx.MoveTo(4, 17), gfx.LineTo(4, 20), gfx.LineTo(20, 20), gfx.LineTo(20, 17),
	)

	IconDownload = strokeIcon(
		gfx.MoveTo(12, 4), gfx.LineTo(12, 16),
		gfx.MoveTo(7, 11), gfx.LineTo(12, 16), gfx.LineTo(17, 11),
		gfx.MoveTo(4, 17), gfx.LineTo(4, 20), gfx.LineTo(20, 20), gfx.LineTo(20, 17),
	)

	IconOverride = strokeIcon(
		gfx.MoveTo(12, 3), gfx.LineTo(21, 8), gfx.LineTo(12, 13), gfx.LineTo(3, 8), gfx.ClosePath(),
		gfx.MoveTo(3, 12.5), gfx.LineTo(12, 17.5), gfx.LineTo(21, 12.5),
		gfx.MoveTo(3, 17), gfx.LineTo(12, 22), gfx.LineTo(21, 17),
	)

	IconArrowUp = strokeIcon(
		gfx.MoveTo(12, 19), gfx.LineTo(12, 5),
		gfx.MoveTo(6, 11), gfx.LineTo(12, 5), gfx.LineTo(18, 11),
	)

	IconArrowDown = strokeIcon(
		gfx.MoveTo(12, 5), gfx.LineTo(12, 19),
		gfx.MoveTo(6, 13), gfx.LineTo(12, 19), gfx.LineTo(18, 13),
	)

	IconResources = strokeIcon(
		gfx.MoveTo(4, 6),
		gfx.CubicTo(4, 4.3, 7.6, 3, 12, 3),
		gfx.CubicTo(16.4, 3, 20, 4.3, 20, 6),
		gfx.CubicTo(20, 7.7, 16.4, 9, 12, 9),
		gfx.CubicTo(7.6, 9, 4, 7.7, 4, 6),
		gfx.MoveTo(4, 6), gfx.LineTo(4, 18),
		gfx.CubicTo(4, 19.7, 7.6, 21, 12, 21),
		gfx.CubicTo(16.4, 21, 20, 19.7, 20, 18),
		gfx.LineTo(20, 6),
		gfx.MoveTo(4, 12),
		gfx.CubicTo(4, 13.7, 7.6, 15, 12, 15),
		gfx.CubicTo(16.4, 15, 20, 13.7, 20, 12),
	)
)
