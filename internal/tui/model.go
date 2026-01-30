package tui

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/seanpile/podmortem/internal/analyzer"
	"github.com/seanpile/podmortem/internal/datadog"
)

const defaultWorkerCount = 10

type viewState int

const (
	viewLoading viewState = iota
	viewList
	viewDetail
	viewError
	viewLoadingLogs
)

// Config holds the configuration for the TUI.
type Config struct {
	Query          string
	From           string
	To             string
	DeadThreshold  time.Duration
	LastLogs       int
	Site           string
	ContainerFacet string
	ExcludeTerms   []string
}

// ContainerState holds container info and its logs (loaded lazily).
type ContainerState struct {
	Info     datadog.ContainerInfo
	Logs     []analyzer.LogEntry
	LogsLoaded bool
}

// Model is the main Bubble Tea model.
type Model struct {
	// Config
	query          string
	from           string
	to             string
	deadThreshold  time.Duration
	lastLogs       int
	site           string
	containerFacet string
	excludeTerms   []string

	// State
	state      viewState
	containers []ContainerState
	cursor     int
	err        error

	// Components
	spinner  spinner.Model
	viewport viewport.Model

	// Dimensions
	width  int
	height int

	// Parsed times
	fromTime time.Time
	toTime   time.Time
}

// NewModel creates a new TUI model.
func NewModel(cfg Config) Model {
	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = spinnerStyle

	return Model{
		query:          cfg.Query,
		from:           cfg.From,
		to:             cfg.To,
		deadThreshold:  cfg.DeadThreshold,
		lastLogs:       cfg.LastLogs,
		site:           cfg.Site,
		containerFacet: cfg.ContainerFacet,
		excludeTerms:   cfg.ExcludeTerms,
		state:          viewLoading,
		spinner:        s,
	}
}

// fetchContainersMsg is sent when container fetching completes.
type fetchContainersMsg struct {
	containers []ContainerState
	fromTime   time.Time
	toTime     time.Time
	err        error
}

// fetchLogsMsg is sent when log fetching for a container completes.
type fetchLogsMsg struct {
	containerIdx int
	logs         []analyzer.LogEntry
	err          error
}

// Init initializes the model.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		m.fetchContainers(),
	)
}

func (m Model) fetchContainers() tea.Cmd {
	return func() tea.Msg {
		client, err := datadog.NewClient(m.site)
		if err != nil {
			return fetchContainersMsg{err: err}
		}

		// Parse from time
		fromTime, err := parseTimeOrDuration(m.from)
		if err != nil {
			return fetchContainersMsg{err: fmt.Errorf("invalid --from: %w", err)}
		}

		// Parse to time
		toTime, err := parseTimeOrDuration(m.to)
		if err != nil {
			return fetchContainersMsg{err: fmt.Errorf("invalid --to: %w", err)}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		// Step 1: Get all containers with their last seen timestamp (fast aggregate query)
		containers, err := client.GetContainers(ctx, m.query, fromTime, toTime, m.containerFacet)
		if err != nil {
			return fetchContainersMsg{err: err}
		}

		// Step 2: Filter to dead containers only (based on toTime, not now)
		deadContainers := analyzer.FindDeadContainersAt(containers, m.deadThreshold, toTime)

		// Step 3: If exclude terms are specified, filter out containers with those terms in their logs
		var filteredContainers []datadog.ContainerInfo
		if len(m.excludeTerms) > 0 {
			filteredContainers = filterContainersParallel(ctx, client, deadContainers, m.query, fromTime, toTime, m.containerFacet, m.excludeTerms)
		} else {
			filteredContainers = deadContainers
		}

		// Convert to ContainerState
		states := make([]ContainerState, len(filteredContainers))
		for i, c := range filteredContainers {
			states[i] = ContainerState{Info: c}
		}

		return fetchContainersMsg{containers: states, fromTime: fromTime, toTime: toTime}
	}
}

func (m Model) fetchLogsForContainer(idx int) tea.Cmd {
	return func() tea.Msg {
		if idx >= len(m.containers) {
			return fetchLogsMsg{containerIdx: idx, err: nil}
		}

		client, err := datadog.NewClient(m.site)
		if err != nil {
			return fetchLogsMsg{containerIdx: idx, err: err}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		containerID := m.containers[idx].Info.ID
		logs, err := client.GetContainerLogs(ctx, m.query, containerID, m.fromTime, m.toTime, m.lastLogs, m.containerFacet)
		if err != nil {
			return fetchLogsMsg{containerIdx: idx, err: err}
		}

		return fetchLogsMsg{
			containerIdx: idx,
			logs:         analyzer.ConvertLogs(logs),
		}
	}
}

// filterContainersParallel filters containers by exclude terms using parallel workers.
func filterContainersParallel(ctx context.Context, client *datadog.Client, containers []datadog.ContainerInfo, query string, fromTime, toTime time.Time, containerFacet string, excludeTerms []string) []datadog.ContainerInfo {
	if len(containers) == 0 {
		return nil
	}

	type workItem struct {
		index     int
		container datadog.ContainerInfo
	}

	type resultItem struct {
		index     int
		container datadog.ContainerInfo
		included  bool
	}

	workChan := make(chan workItem, len(containers))
	resultChan := make(chan resultItem, len(containers))

	// Start workers
	workerCount := defaultWorkerCount
	if workerCount > len(containers) {
		workerCount = len(containers)
	}

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for work := range workChan {
				// Fetch last few logs to check for exclude terms
				logs, err := client.GetContainerLogs(ctx, query, work.container.ID, fromTime, toTime, 10, containerFacet)
				if err != nil {
					resultChan <- resultItem{index: work.index, container: work.container, included: false}
					continue
				}

				excluded := false
				for _, log := range logs {
					msg := strings.ToLower(log.Attributes.Message)
					for _, term := range excludeTerms {
						if strings.Contains(msg, strings.ToLower(term)) {
							excluded = true
							break
						}
					}
					if excluded {
						break
					}
				}

				resultChan <- resultItem{index: work.index, container: work.container, included: !excluded}
			}
		}()
	}

	// Send work
	for i, c := range containers {
		workChan <- workItem{index: i, container: c}
	}
	close(workChan)

	// Wait and close results
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	// Collect results
	results := make([]resultItem, 0, len(containers))
	for r := range resultChan {
		results = append(results, r)
	}

	// Sort by original index to maintain order
	for i := 0; i < len(results)-1; i++ {
		for j := i + 1; j < len(results); j++ {
			if results[i].index > results[j].index {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	// Filter to included containers
	var filtered []datadog.ContainerInfo
	for _, r := range results {
		if r.included {
			filtered = append(filtered, r.container)
		}
	}

	return filtered
}

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.viewport.Width = msg.Width - 4
		m.viewport.Height = msg.Height - 6
		return m, nil

	case fetchContainersMsg:
		if msg.err != nil {
			m.err = msg.err
			m.state = viewError
			return m, nil
		}
		m.containers = msg.containers
		m.fromTime = msg.fromTime
		m.toTime = msg.toTime
		m.state = viewList
		return m, nil

	case fetchLogsMsg:
		if msg.err != nil {
			m.err = msg.err
			m.state = viewError
			return m, nil
		}
		if msg.containerIdx < len(m.containers) {
			m.containers[msg.containerIdx].Logs = msg.logs
			m.containers[msg.containerIdx].LogsLoaded = true
			m.setupViewport()
		}
		m.state = viewDetail
		return m, nil

	case spinner.TickMsg:
		if m.state == viewLoading || m.state == viewLoadingLogs {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil
	}

	// Handle viewport scrolling
	if m.state == viewDetail {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}

	return m, nil
}

func (m Model) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.String() == "q" || msg.String() == "ctrl+c":
		return m, tea.Quit

	case msg.String() == "esc":
		if m.state == viewDetail {
			m.state = viewList
		}
		return m, nil

	case msg.String() == "enter":
		if m.state == viewList && len(m.containers) > 0 {
			c := m.containers[m.cursor]
			if c.LogsLoaded {
				m.state = viewDetail
				m.setupViewport()
				return m, nil
			}
			// Need to fetch logs
			m.state = viewLoadingLogs
			return m, tea.Batch(m.spinner.Tick, m.fetchLogsForContainer(m.cursor))
		}
		return m, nil

	case msg.String() == "up" || msg.String() == "k":
		if m.state == viewList && m.cursor > 0 {
			m.cursor--
		} else if m.state == viewDetail {
			m.viewport.SetYOffset(m.viewport.YOffset - 1)
		}
		return m, nil

	case msg.String() == "down" || msg.String() == "j":
		if m.state == viewList && m.cursor < len(m.containers)-1 {
			m.cursor++
		} else if m.state == viewDetail {
			m.viewport.SetYOffset(m.viewport.YOffset + 1)
		}
		return m, nil

	case msg.String() == "o":
		if m.state == viewDetail && m.cursor < len(m.containers) {
			m.openInDataDog()
		}
		return m, nil

	case msg.String() == "ctrl+p":
		if m.state == viewDetail && m.cursor > 0 {
			m.cursor--
			return m.loadCurrentContainerLogs()
		}
		return m, nil

	case msg.String() == "ctrl+n":
		if m.state == viewDetail && m.cursor < len(m.containers)-1 {
			m.cursor++
			return m.loadCurrentContainerLogs()
		}
		return m, nil
	}

	return m, nil
}

// loadCurrentContainerLogs loads logs for the current container or shows them if already loaded.
func (m Model) loadCurrentContainerLogs() (tea.Model, tea.Cmd) {
	if m.cursor >= len(m.containers) {
		return m, nil
	}
	c := m.containers[m.cursor]
	if c.LogsLoaded {
		m.setupViewport()
		return m, nil
	}
	// Need to fetch logs
	m.state = viewLoadingLogs
	return m, tea.Batch(m.spinner.Tick, m.fetchLogsForContainer(m.cursor))
}

// openInDataDog opens the current container's logs in the DataDog web UI.
func (m *Model) openInDataDog() {
	c := m.containers[m.cursor]

	// Build the query: base query + container filter
	query := fmt.Sprintf("%s %s:%s", m.query, m.containerFacet, c.Info.ID)

	// Determine time range from the logs shown
	var fromTS, toTS int64
	if len(c.Logs) > 0 {
		// Logs are sorted newest first, so last log is oldest
		oldest := c.Logs[len(c.Logs)-1].Timestamp
		newest := c.Logs[0].Timestamp
		// Add some buffer (1 minute before oldest, 1 minute after newest)
		fromTS = oldest.Add(-1 * time.Minute).UnixMilli()
		toTS = newest.Add(1 * time.Minute).UnixMilli()
	} else {
		// Fallback to the query time range
		fromTS = m.fromTime.UnixMilli()
		toTS = m.toTime.UnixMilli()
	}

	// Construct the DataDog URL
	// Format: https://app.<site>/logs?query=<query>&from_ts=<ms>&to_ts=<ms>&live=false
	// live=false is required to use the absolute time range instead of defaulting to live mode
	ddURL := fmt.Sprintf("https://app.%s/logs?query=%s&from_ts=%d&to_ts=%d&live=false",
		m.site,
		url.QueryEscape(query),
		fromTS,
		toTS,
	)

	// Open in browser
	openBrowser(ddURL)
}

// openBrowser opens a URL in the default browser.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	_ = cmd.Start()
}

func (m *Model) setupViewport() {
	if m.cursor >= len(m.containers) {
		return
	}

	c := m.containers[m.cursor]

	var content strings.Builder
	for _, entry := range c.Logs {
		content.WriteString(formatLogEntry(entry, m.width-4))
		content.WriteString("\n")
	}

	m.viewport = viewport.New(m.width-4, m.height-6)
	m.viewport.SetContent(content.String())
}

// View renders the model.
func (m Model) View() string {
	switch m.state {
	case viewLoading:
		return renderLoadingView(m)
	case viewLoadingLogs:
		return renderLoadingLogsView(m)
	case viewList:
		return renderListView(m)
	case viewDetail:
		return renderDetailView(m)
	case viewError:
		return renderErrorView(m)
	default:
		return "Unknown state"
	}
}

// parseTimeOrDuration parses a time string that can be:
// - "now" -> current time
// - a duration like "1h", "30m", "2d" -> time.Now() minus that duration
// - an ISO8601 timestamp like "2025-01-28T12:00:00"
func parseTimeOrDuration(s string) (time.Time, error) {
	if s == "now" || s == "" {
		return time.Now(), nil
	}

	// Try parsing as ISO8601 timestamp first
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	// Try without timezone
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local); err == nil {
		return t, nil
	}
	// Try date only
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t, nil
	}

	// Try parsing as duration
	dur, err := parseDuration(s)
	if err != nil {
		return time.Time{}, err
	}
	return time.Now().Add(-dur), nil
}

// parseDuration parses a duration string like "1h", "30m", "2d".
func parseDuration(s string) (time.Duration, error) {
	// Handle day suffix (not supported by time.ParseDuration)
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		var num int
		for _, c := range numStr {
			if c >= '0' && c <= '9' {
				num = num*10 + int(c-'0')
			}
		}
		if num == 0 {
			return 0, fmt.Errorf("invalid duration: %s", s)
		}
		return time.Duration(num) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}
