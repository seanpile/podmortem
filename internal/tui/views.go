package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/seanpile/podmortem/internal/analyzer"
)

func renderLoadingView(m Model) string {
	var b strings.Builder
	b.WriteString(spinnerStyle.Render(m.spinner.View()))
	b.WriteString(" Fetching containers from DataDog...\n")
	b.WriteString(dimStyle.Render("  Query: "))
	b.WriteString(dimStyle.Render(m.query))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("  Time range: "))
	b.WriteString(dimStyle.Render(formatTimeRange(m.from, m.to)))
	b.WriteString("\n")
	return b.String()
}

func renderLoadingLogsView(m Model) string {
	var b strings.Builder
	containerID := ""
	if m.cursor < len(m.containers) {
		containerID = m.containers[m.cursor].Info.ID
		if len(containerID) > 12 {
			containerID = containerID[:12]
		}
	}
	b.WriteString(spinnerStyle.Render(m.spinner.View()))
	b.WriteString(fmt.Sprintf(" Fetching logs for container %s...\n", containerID))
	return b.String()
}

func renderListView(m Model) string {
	if len(m.containers) == 0 {
		return renderEmptyView(m)
	}

	var b strings.Builder

	// Header
	header := titleStyle.Render(fmt.Sprintf("Dead Containers (%d found)", len(m.containers)))
	b.WriteString(boxStyle.Width(m.width - 2).Render(header))
	b.WriteString("\n\n")

	// Container list
	visibleCount := min(m.height-8, len(m.containers))
	start := 0
	if m.cursor >= visibleCount {
		start = m.cursor - visibleCount + 1
	}
	end := min(start+visibleCount, len(m.containers))

	for i := start; i < end; i++ {
		c := m.containers[i]
		line := renderContainerLine(c, i == m.cursor, m.width)
		b.WriteString(line)
		b.WriteString("\n")
	}

	// Status bar
	b.WriteString("\n")
	b.WriteString(renderStatusBar(m))

	return b.String()
}

func renderContainerLine(c ContainerState, selected bool, width int) string {
	ago := formatDuration(time.Since(c.Info.LastSeen))

	// Truncate container ID if too long
	id := c.Info.ID
	if len(id) > 12 {
		id = id[:12]
	}

	// Format: "  <id>  <ago> ago  [status] <message>"
	prefix := fmt.Sprintf("  %s  %s ago  ", id, ago)

	// Add status badge and message
	status := c.Info.LastLogStatus
	if status == "" {
		status = "info"
	}
	statusBadge := fmt.Sprintf("[%s]", status)

	// Calculate available width for message
	// Account for prefix, status badge, and some padding
	availableWidth := width - len(prefix) - len(statusBadge) - 4
	if availableWidth < 10 {
		availableWidth = 10
	}

	msg := c.Info.LastLogMessage
	// Remove newlines from message
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len(msg) > availableWidth {
		msg = msg[:availableWidth-3] + "..."
	}

	if selected {
		return selectedStyle.Render(fmt.Sprintf("▸ %s  %s ago  ", id, ago)) +
			styleLogStatus(status) + " " +
			normalStyle.Render(msg)
	}
	return normalStyle.Render(prefix) + styleLogStatus(status) + " " + dimStyle.Render(msg)
}

func renderDetailView(m Model) string {
	if m.cursor >= len(m.containers) {
		return "No container selected"
	}

	c := m.containers[m.cursor]

	var b strings.Builder

	// Header with position indicator
	position := fmt.Sprintf("[%d/%d]", m.cursor+1, len(m.containers))
	header := titleStyle.Render(fmt.Sprintf("Container: %s  %s", c.Info.ID, position))
	headerBox := boxStyle.Width(m.width - 2).Render(header)
	b.WriteString(headerBox)
	b.WriteString("\n\n")

	// Log viewport
	b.WriteString(m.viewport.View())
	b.WriteString("\n")

	// Status bar
	statusBar := helpStyle.Render(" ↑↓/jk scroll | ctrl-p/n prev/next container | o open in DataDog | esc back | q quit")
	b.WriteString(statusBar)

	return b.String()
}

func renderEmptyView(m Model) string {
	var b strings.Builder

	msg := "No dead containers found"
	b.WriteString(titleStyle.Render(msg))
	b.WriteString("\n\n")
	b.WriteString(dimStyle.Render("Query: "))
	b.WriteString(dimStyle.Render(m.query))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("Time range: "))
	b.WriteString(dimStyle.Render(formatTimeRange(m.from, m.to)))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf("Dead threshold: %s\n", m.deadThreshold)))
	b.WriteString("\n")
	b.WriteString(normalStyle.Render("All containers have recent activity, or no containers matched the query."))
	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("Press q to quit"))

	return b.String()
}

func renderErrorView(m Model) string {
	var b strings.Builder

	errTitle := lipgloss.NewStyle().
		Foreground(errorColor).
		Bold(true).
		Render("Error")

	b.WriteString(errTitle)
	b.WriteString("\n\n")
	b.WriteString(normalStyle.Render(m.err.Error()))
	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("Press q to quit"))

	return b.String()
}

func renderStatusBar(m Model) string {
	left := dimStyle.Render(fmt.Sprintf("Query: %s | Threshold: %s",
		truncate(m.query, 30), m.deadThreshold))
	right := helpStyle.Render("↑↓ navigate | enter select | q quit")

	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		gap = 1
	}

	return left + strings.Repeat(" ", gap) + right
}

func formatLogEntry(entry analyzer.LogEntry, width int) string {
	ts := entry.Timestamp.Format("2006-01-02 15:04:05")
	status := styleLogStatus(entry.Status)

	// Calculate available width for message
	prefix := fmt.Sprintf("%s  %s  ", ts, entry.Status)
	msgWidth := width - len(prefix) - 4
	if msgWidth < 20 {
		msgWidth = 20
	}

	msg := entry.Message
	if len(msg) > msgWidth {
		msg = msg[:msgWidth-3] + "..."
	}

	return fmt.Sprintf("%s  %s  %s", dimStyle.Render(ts), status, normalStyle.Render(msg))
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

// formatTimeRange formats the from/to time range for display.
func formatTimeRange(from, to string) string {
	// Format 'from' - if it looks like a duration, prefix with "last"
	fromDisplay := from
	if isDuration(from) {
		fromDisplay = "last " + from
	}

	// Format 'to' - "now" is displayed as-is, durations get "ago" suffix, timestamps as-is
	toDisplay := to
	if to == "now" || to == "" {
		toDisplay = "now"
	} else if isDuration(to) {
		toDisplay = to + " ago"
	}

	return fmt.Sprintf("%s to %s", fromDisplay, toDisplay)
}

// isDuration checks if a string looks like a duration (e.g., "1h", "30m", "2d")
func isDuration(s string) bool {
	if s == "" || s == "now" {
		return false
	}
	// Check if it ends with a time unit and starts with digits
	if len(s) < 2 {
		return false
	}
	lastChar := s[len(s)-1]
	if lastChar != 'h' && lastChar != 'm' && lastChar != 's' && lastChar != 'd' {
		return false
	}
	// Check that the prefix is numeric
	for _, c := range s[:len(s)-1] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
