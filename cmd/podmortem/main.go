package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"github.com/seanpile/podmortem/internal/analyzer"
	"github.com/seanpile/podmortem/internal/datadog"
	"github.com/seanpile/podmortem/internal/tui"
)

const defaultWorkerCount = 10

func main() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

var (
	query          string
	from           string
	to             string
	deadThreshold  string
	lastLogs       int
	site           string
	containerFacet string
	excludeTerms   string
	jsonOutput     bool
)

var rootCmd = &cobra.Command{
	Use:   "podmortem",
	Short: "DataDog dead container log viewer",
	Long: `Podmortem queries DataDog logs, identifies "dead" containers (no recent logs),
and displays their last log messages to help debug crashes and OOMs.

Requires DD_API_KEY and DD_APP_KEY environment variables to be set.`,
	RunE: run,
}

func init() {
	rootCmd.Flags().StringVarP(&query, "query", "q", "", "DataDog log query (required)")
	rootCmd.Flags().StringVarP(&from, "from", "f", "1h", "Start of time window (e.g., 1h, 30m, 2d, or 2025-01-28T12:00:00)")
	rootCmd.Flags().StringVar(&to, "to", "now", "End of time window (e.g., now, 1h, or 2025-01-28T16:00:00)")
	rootCmd.Flags().StringVarP(&deadThreshold, "dead-threshold", "t", "5m", "Duration without logs to consider dead")
	rootCmd.Flags().IntVarP(&lastLogs, "last-logs", "n", 50, "Number of logs to display per container")
	rootCmd.Flags().StringVar(&site, "site", "datadoghq.com", "DataDog site (e.g., datadoghq.eu for EU)")
	rootCmd.Flags().StringVar(&containerFacet, "container-facet", "@container_id", "DataDog facet for container ID (e.g., @container_id, container_id)")
	rootCmd.Flags().StringVarP(&excludeTerms, "exclude-terms", "x", "", "Comma-separated terms; exclude containers with these in last logs (e.g., \"shutdown,SIGTERM,graceful\")")
	rootCmd.Flags().BoolVar(&jsonOutput, "json", false, "Output results as JSON instead of running TUI")

	_ = rootCmd.MarkFlagRequired("query")
}

func run(cmd *cobra.Command, args []string) error {
	// Validate environment variables
	if os.Getenv("DD_API_KEY") == "" {
		return fmt.Errorf("DD_API_KEY environment variable is not set")
	}
	if os.Getenv("DD_APP_KEY") == "" {
		return fmt.Errorf("DD_APP_KEY environment variable is not set")
	}

	// Parse dead threshold duration
	threshold, err := parseDuration(deadThreshold)
	if err != nil {
		return fmt.Errorf("invalid dead-threshold: %w", err)
	}

	// Parse exclude terms
	var excludeList []string
	if excludeTerms != "" {
		for _, term := range strings.Split(excludeTerms, ",") {
			term = strings.TrimSpace(term)
			if term != "" {
				excludeList = append(excludeList, term)
			}
		}
	}

	// JSON output mode
	if jsonOutput {
		return runJSON(query, from, to, threshold, lastLogs, site, containerFacet, excludeList)
	}

	// Create and run TUI
	cfg := tui.Config{
		Query:          query,
		From:           from,
		To:             to,
		DeadThreshold:  threshold,
		LastLogs:       lastLogs,
		Site:           site,
		ContainerFacet: containerFacet,
		ExcludeTerms:   excludeList,
	}

	model := tui.NewModel(cfg)
	p := tea.NewProgram(model, tea.WithAltScreen())

	if _, err := p.Run(); err != nil {
		return fmt.Errorf("error running TUI: %w", err)
	}

	return nil
}

// JSONOutput is the structure for JSON output mode.
type JSONOutput struct {
	Query         string          `json:"query"`
	From          string          `json:"from"`
	To            string          `json:"to"`
	DeadThreshold string          `json:"dead_threshold"`
	Containers    []JSONContainer `json:"containers"`
}

// JSONContainer represents a container in JSON output.
type JSONContainer struct {
	ID       string    `json:"id"`
	LastSeen time.Time `json:"last_seen"`
	Logs     []JSONLog `json:"logs"`
}

// JSONLog represents a log entry in JSON output.
type JSONLog struct {
	Timestamp time.Time `json:"timestamp"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	Service   string    `json:"service,omitempty"`
	Host      string    `json:"host,omitempty"`
}

func runJSON(query, from, to string, threshold time.Duration, lastLogs int, site, containerFacet string, excludeTerms []string) error {
	client, err := datadog.NewClient(site)
	if err != nil {
		return err
	}

	// Parse times
	fromTime, err := parseTimeOrDuration(from)
	if err != nil {
		return fmt.Errorf("invalid --from: %w", err)
	}
	toTime, err := parseTimeOrDuration(to)
	if err != nil {
		return fmt.Errorf("invalid --to: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Fetch containers
	containers, err := client.GetContainers(ctx, query, fromTime, toTime, containerFacet)
	if err != nil {
		return err
	}

	// Filter to dead containers
	deadContainers := analyzer.FindDeadContainersAt(containers, threshold, toTime)

	// Fetch logs in parallel using worker pool
	jsonContainers := fetchLogsParallel(ctx, client, deadContainers, query, fromTime, toTime, lastLogs, containerFacet, excludeTerms)

	// Build output
	output := JSONOutput{
		Query:         query,
		From:          from,
		To:            to,
		DeadThreshold: threshold.String(),
		Containers:    jsonContainers,
	}

	// Marshal and print
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(output)
}

func truncateID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// containerWork represents a unit of work for the worker pool.
type containerWork struct {
	index     int
	container datadog.ContainerInfo
}

// containerResult represents the result of fetching logs for a container.
type containerResult struct {
	index     int
	container JSONContainer
	excluded  bool
	err       error
}

// fetchLogsParallel fetches logs for all containers using a worker pool.
func fetchLogsParallel(ctx context.Context, client *datadog.Client, containers []datadog.ContainerInfo, query string, fromTime, toTime time.Time, lastLogs int, containerFacet string, excludeTerms []string) []JSONContainer {
	if len(containers) == 0 {
		return nil
	}

	// Channels for work distribution and result collection
	workChan := make(chan containerWork, len(containers))
	resultChan := make(chan containerResult, len(containers))

	// Start workers
	var wg sync.WaitGroup
	workerCount := defaultWorkerCount
	if workerCount > len(containers) {
		workerCount = len(containers)
	}

	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for work := range workChan {
				result := processContainer(ctx, client, work, query, fromTime, toTime, lastLogs, containerFacet, excludeTerms)
				resultChan <- result
			}
		}()
	}

	// Send work to workers
	for i, c := range containers {
		workChan <- containerWork{index: i, container: c}
	}
	close(workChan)

	// Wait for all workers to finish and close result channel
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	// Collect results
	results := make([]containerResult, 0, len(containers))
	for result := range resultChan {
		results = append(results, result)
	}

	// Sort by original index to maintain order
	sortedResults := make([]containerResult, len(results))
	copy(sortedResults, results)
	for i := 0; i < len(sortedResults)-1; i++ {
		for j := i + 1; j < len(sortedResults); j++ {
			if sortedResults[i].index > sortedResults[j].index {
				sortedResults[i], sortedResults[j] = sortedResults[j], sortedResults[i]
			}
		}
	}

	// Filter out errors and excluded containers
	var jsonContainers []JSONContainer
	for _, r := range sortedResults {
		if r.err != nil || r.excluded {
			continue
		}
		jsonContainers = append(jsonContainers, r.container)
	}

	return jsonContainers
}

// processContainer fetches logs for a single container and checks exclude terms.
func processContainer(ctx context.Context, client *datadog.Client, work containerWork, query string, fromTime, toTime time.Time, lastLogs int, containerFacet string, excludeTerms []string) containerResult {
	c := work.container

	logs, err := client.GetContainerLogs(ctx, query, c.ID, fromTime, toTime, lastLogs, containerFacet)
	if err != nil {
		return containerResult{index: work.index, err: err}
	}

	// Check exclude terms
	if len(excludeTerms) > 0 {
		for _, log := range logs {
			msg := strings.ToLower(log.Attributes.Message)
			for _, term := range excludeTerms {
				if strings.Contains(msg, strings.ToLower(term)) {
					return containerResult{index: work.index, excluded: true}
				}
			}
		}
	}

	// Convert logs
	var jsonLogs []JSONLog
	for _, log := range logs {
		jsonLogs = append(jsonLogs, JSONLog{
			Timestamp: log.Attributes.Timestamp,
			Status:    log.Attributes.Status,
			Message:   log.Attributes.Message,
			Service:   log.Attributes.Service,
			Host:      log.Attributes.Host,
		})
	}

	return containerResult{
		index: work.index,
		container: JSONContainer{
			ID:       c.ID,
			LastSeen: c.LastSeen,
			Logs:     jsonLogs,
		},
	}
}

// parseTimeOrDuration parses a time string that can be "now", a duration, or an ISO8601 timestamp.
func parseTimeOrDuration(s string) (time.Time, error) {
	if s == "now" || s == "" {
		return time.Now(), nil
	}

	// Try parsing as ISO8601 timestamp first
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local); err == nil {
		return t, nil
	}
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
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		var num int
		for _, c := range numStr {
			if c >= '0' && c <= '9' {
				num = num*10 + int(c-'0')
			} else {
				return 0, fmt.Errorf("invalid duration: %s", s)
			}
		}
		if num == 0 {
			return 0, fmt.Errorf("invalid duration: %s", s)
		}
		return time.Duration(num) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}
