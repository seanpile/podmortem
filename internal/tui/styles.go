package tui

import "github.com/charmbracelet/lipgloss"

var (
	// Colors
	primaryColor   = lipgloss.Color("99")  // Purple
	secondaryColor = lipgloss.Color("243") // Gray
	accentColor    = lipgloss.Color("212") // Pink
	errorColor     = lipgloss.Color("196") // Red
	warnColor      = lipgloss.Color("214") // Orange
	infoColor      = lipgloss.Color("39")  // Blue
	successColor   = lipgloss.Color("82")  // Green

	// Box styles
	boxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(primaryColor).
			Padding(0, 1)

	// Title style
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(primaryColor)

	// Selected item style
	selectedStyle = lipgloss.NewStyle().
			Foreground(accentColor).
			Bold(true)

	// Normal item style
	normalStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("252"))

	// Dimmed style
	dimStyle = lipgloss.NewStyle().
			Foreground(secondaryColor)

	// Status bar style
	statusBarStyle = lipgloss.NewStyle().
			Foreground(secondaryColor)

	// Log level styles
	errorLogStyle = lipgloss.NewStyle().
			Foreground(errorColor).
			Bold(true)

	warnLogStyle = lipgloss.NewStyle().
			Foreground(warnColor)

	infoLogStyle = lipgloss.NewStyle().
			Foreground(infoColor)

	debugLogStyle = lipgloss.NewStyle().
			Foreground(secondaryColor)

	// Spinner style
	spinnerStyle = lipgloss.NewStyle().
			Foreground(primaryColor)

	// Help style
	helpStyle = lipgloss.NewStyle().
			Foreground(secondaryColor)
)

func styleLogStatus(status string) string {
	switch status {
	case "error", "critical", "emergency", "alert":
		return errorLogStyle.Render("[" + status + "]")
	case "warn", "warning":
		return warnLogStyle.Render("[" + status + "]")
	case "info", "notice":
		return infoLogStyle.Render("[" + status + "]")
	default:
		return debugLogStyle.Render("[" + status + "]")
	}
}
