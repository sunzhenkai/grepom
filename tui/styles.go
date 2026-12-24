package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Adaptive color palette that works cleanly on both dark and light terminals.
var (
	colorPrimary = lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#60A5FA"}
	colorAccent  = lipgloss.AdaptiveColor{Light: "#7C3AED", Dark: "#A78BFA"}
	colorSuccess = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	colorWarning = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	colorDanger  = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}
	colorMuted   = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"}
	colorBorder  = lipgloss.AdaptiveColor{Light: "#D1D5DB", Dark: "#374151"}
	colorRowBg   = lipgloss.AdaptiveColor{Light: "#E0E7FF", Dark: "#1E293B"}
	colorRowFg   = lipgloss.AdaptiveColor{Light: "#111827", Dark: "#F8FAFC"}

	styleBrand = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FFFFFF")).
			Background(colorPrimary).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	styleMuted = lipgloss.NewStyle().Foreground(colorMuted)
	styleBold  = lipgloss.NewStyle().Bold(true)

	styleSuccess = lipgloss.NewStyle().Foreground(colorSuccess)
	styleWarning = lipgloss.NewStyle().Foreground(colorWarning)
	styleDanger  = lipgloss.NewStyle().Foreground(colorDanger)
	styleAccent  = lipgloss.NewStyle().Foreground(colorAccent)
	stylePrimary = lipgloss.NewStyle().Foreground(colorPrimary)

	styleSelectedRow = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorRowFg).
				Background(colorRowBg)

	stylePanel = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1)

	styleModal = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorPrimary).
			Padding(1, 2)

	styleKeyHint = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)
)

// truncateDisplay truncates s to at most maxCols visual columns, appending "..." when trimmed.
func truncateDisplay(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	if maxCols <= 3 {
		runes := []rune(s)
		var out strings.Builder
		w := 0
		for _, r := range runes {
			rw := lipgloss.Width(string(r))
			if w+rw > maxCols {
				break
			}
			out.WriteRune(r)
			w += rw
		}
		return out.String()
	}
	limit := maxCols - 3
	var out strings.Builder
	w := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > limit {
			break
		}
		out.WriteRune(r)
		w += rw
	}
	out.WriteString("...")
	return out.String()
}

// padRight pads s on the right with spaces to reach width visual columns (truncating if wider).
func padRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	t := truncateDisplay(s, width)
	w := lipgloss.Width(t)
	if w >= width {
		return t
	}
	return t + strings.Repeat(" ", width-w)
}

// formatKeyHints joins key/label pairs within maxCols, dropping trailing hints cleanly on narrow terminals.
func formatKeyHints(pairs [][2]string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	for i, p := range pairs {
		raw := p[0] + " " + p[1]
		sep := ""
		sepW := 0
		if i > 0 {
			sep = "  "
			sepW = 2
		}
		need := sepW + lipgloss.Width(raw)
		if used+need > maxCols {
			if used == 0 {
				return truncateDisplay(raw, maxCols)
			}
			break
		}
		out.WriteString(sep)
		out.WriteString(styleKeyHint.Render(p[0]))
		out.WriteString(" ")
		out.WriteString(styleMuted.Render(p[1]))
		used += need
	}
	return out.String()
}

// renderProgressBar draws a compact ASCII/block progress bar of the given width.
func renderProgressBar(done, total, width int) string {
	if width < 4 {
		width = 4
	}
	if total <= 0 {
		return "[" + strings.Repeat("-", width) + "]"
	}
	if done < 0 {
		done = 0
	}
	if done > total {
		done = total
	}
	filled := (done * width) / total
	return "[" + strings.Repeat("=", filled) + strings.Repeat("-", width-filled) + "]"
}
