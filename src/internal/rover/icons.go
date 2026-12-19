package rover

import (
	"github.com/nsgo-dev/nsgo-tsx/pkg/ui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

// init registers the NSGo styled controls (nsgo/ui) and the Lucide icons the
// page names, so the binary carries only the icons it draws.
func init() {
	ui.Icons(map[string]func() *core.SVG{
		"activity":             lucide.Activity,
		"arrow-down":           lucide.ArrowDown,
		"arrow-left-right":     lucide.ArrowLeftRight,
		"arrow-up":             lucide.ArrowUp,
		"arrow-up-down":        lucide.ArrowUpDown,
		"calendar-clock":       lucide.CalendarClock,
		"chart-pie":            lucide.ChartPie,
		"check":                lucide.Check,
		"chevron-down":         lucide.ChevronDown,
		"chevron-right":        lucide.ChevronRight,
		"chevron-up":           lucide.ChevronUp,
		"chevrons-up-down":     lucide.ChevronsUpDown,
		"circle-alert":         lucide.CircleAlert,
		"circle-check":         lucide.CircleCheck,
		"circle-question-mark": lucide.CircleQuestionMark,
		"clock":                lucide.Clock,
		"code":                 lucide.Code,
		"copy":                 lucide.Copy,
		"download":             lucide.Download,
		"ellipsis-vertical":    lucide.EllipsisVertical,
		"external-link":        lucide.ExternalLink,
		"eye":                  lucide.Eye,
		"file-text":            lucide.FileText,
		"git-branch":           lucide.GitBranch,
		"globe":                lucide.Globe,
		"grip-vertical":        lucide.GripVertical,
		"history":              lucide.RotateCcwClock,
		"inbox":                lucide.Inbox,
		"info":                 lucide.Info,
		"layout-grid":          lucide.LayoutGrid,
		"lightbulb":            lucide.Lightbulb,
		"link":                 lucide.Link,
		"list":                 lucide.List,
		"list-filter":          lucide.ListFilter,
		"loader-circle":        lucide.LoaderCircle,
		"moon":                 lucide.Moon,
		"network":              lucide.Network,
		"pause":                lucide.Pause,
		"pencil":               lucide.Pencil,
		"pie-chart":            lucide.ChartPie,
		"play":                 lucide.Play,
		"plus":                 lucide.Plus,
		"refresh-cw":           lucide.RefreshCw,
		"search":               lucide.Search,
		"search-x":             lucide.SearchX,
		"server":               lucide.Server,
		"settings":             lucide.Settings,
		"settings-2":           lucide.Settings2,
		"shield-check":         lucide.ShieldCheck,
		"sliders-horizontal":   lucide.SlidersHorizontal,
		"sparkles":             lucide.Sparkles,
		"sun":                  lucide.Sun,
		"trash":                lucide.Trash,
		"upload":               lucide.Upload,
		"wifi":                 lucide.Wifi,
		"x":                    lucide.X,
		"zap":                  lucide.Zap,
		"zap-off":              lucide.ZapOff,
	})
}
