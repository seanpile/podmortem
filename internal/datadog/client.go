package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

const defaultWorkerCount = 10

const (
	maxPageSize       = 1000
	maxAggregateLimit = 1000
	defaultTimeout    = 30 * time.Second
)

// Client is a DataDog API client for querying logs.
type Client struct {
	apiKey string
	appKey string
	site   string
	client *http.Client
}

// NewClient creates a new DataDog client using environment variables for authentication.
func NewClient(site string) (*Client, error) {
	apiKey := os.Getenv("DD_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("DD_API_KEY environment variable is not set")
	}

	appKey := os.Getenv("DD_APP_KEY")
	if appKey == "" {
		return nil, fmt.Errorf("DD_APP_KEY environment variable is not set")
	}

	return &Client{
		apiKey: apiKey,
		appKey: appKey,
		site:   site,
		client: &http.Client{Timeout: defaultTimeout},
	}, nil
}

// ContainerInfo holds basic info about a container from aggregation.
type ContainerInfo struct {
	ID             string
	LastSeen       time.Time
	LastLogMessage string
	LastLogStatus  string
}

// GetContainers uses the aggregate API to get unique container_ids and their last seen timestamp.
func (c *Client) GetContainers(ctx context.Context, query string, from time.Time, to time.Time, containerFacet string) ([]ContainerInfo, error) {
	var containerIDs []string
	var cursor string

	// Step 1: Get all container IDs using the facet API
	for {
		resp, err := c.aggregatePage(ctx, query, from, to, cursor, containerFacet)
		if err != nil {
			return nil, err
		}

		// Debug: if first page has no buckets, show raw response
		if len(resp.Data.Buckets) == 0 && cursor == "" {
			preview := resp.RawResponse
			if len(preview) > 500 {
				preview = preview[:500] + "..."
			}
			return nil, fmt.Errorf("no containers found (0 buckets). Facet: '%s'. Response: %s", containerFacet, preview)
		}

		for _, bucket := range resp.Data.Buckets {
			containerID, ok := bucket.By[containerFacet]
			if !ok {
				continue
			}
			containerIDs = append(containerIDs, containerID)
		}

		// Stop if no more pages
		if resp.Meta.Page.After == "" {
			break
		}

		cursor = resp.Meta.Page.After
	}

	// Step 2: For each container, fetch its most recent log to get the timestamp (in parallel)
	containers := c.fetchLastSeenParallel(ctx, query, containerIDs, from, to, containerFacet)

	return containers, nil
}

// fetchLastSeenParallel fetches last-seen timestamps for containers in parallel.
func (c *Client) fetchLastSeenParallel(ctx context.Context, query string, containerIDs []string, from, to time.Time, containerFacet string) []ContainerInfo {
	if len(containerIDs) == 0 {
		return nil
	}

	type result struct {
		index     int
		container ContainerInfo
		err       error
	}

	workChan := make(chan int, len(containerIDs))
	resultChan := make(chan result, len(containerIDs))

	// Start workers
	workerCount := defaultWorkerCount
	if workerCount > len(containerIDs) {
		workerCount = len(containerIDs)
	}

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range workChan {
				containerID := containerIDs[idx]
				info, err := c.getContainerLastSeen(ctx, query, containerID, from, to, containerFacet)
				if err != nil {
					resultChan <- result{index: idx, err: err}
				} else {
					resultChan <- result{
						index:     idx,
						container: info,
					}
				}
			}
		}()
	}

	// Send work
	for i := range containerIDs {
		workChan <- i
	}
	close(workChan)

	// Wait and close results
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	// Collect results
	results := make([]result, 0, len(containerIDs))
	for r := range resultChan {
		results = append(results, r)
	}

	// Sort by original index
	for i := 0; i < len(results)-1; i++ {
		for j := i + 1; j < len(results); j++ {
			if results[i].index > results[j].index {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	// Filter successful results
	var containers []ContainerInfo
	for _, r := range results {
		if r.err == nil {
			containers = append(containers, r.container)
		}
	}

	return containers
}

// getContainerLastSeen fetches the most recent log for a container and returns its info.
func (c *Client) getContainerLastSeen(ctx context.Context, baseQuery string, containerID string, from time.Time, to time.Time, containerFacet string) (ContainerInfo, error) {
	logs, err := c.GetContainerLogs(ctx, baseQuery, containerID, from, to, 1, containerFacet)
	if err != nil {
		return ContainerInfo{}, err
	}
	if len(logs) == 0 {
		return ContainerInfo{}, fmt.Errorf("no logs found")
	}
	return ContainerInfo{
		ID:             containerID,
		LastSeen:       logs[0].Attributes.Timestamp,
		LastLogMessage: logs[0].Attributes.Message,
		LastLogStatus:  logs[0].Attributes.Status,
	}, nil
}

func (c *Client) aggregatePage(ctx context.Context, query string, from time.Time, to time.Time, cursor string, containerFacet string) (*AggregateResponse, error) {
	// Use the v1 facet_info endpoint that DataDog UI uses
	url := fmt.Sprintf("https://api.%s/api/v1/logs-analytics/facet_info?type=logs", c.site)

	// Calculate time range
	var fromStr, toStr string

	// Handle "to" time
	if to.IsZero() || time.Since(to) < time.Minute {
		toStr = "now"
	} else {
		// Calculate seconds from now to the "to" time
		secondsAgo := int(time.Since(to).Seconds())
		toStr = fmt.Sprintf("now-%ds", secondsAgo)
	}

	// Calculate seconds from "to" to "from"
	secondsRange := int(to.Sub(from).Seconds())
	if secondsRange < 60 {
		secondsRange = 3600 // Default to 1 hour if calculation seems wrong
	}

	// fromStr is relative to toStr
	if toStr == "now" {
		fromStr = fmt.Sprintf("now-%ds", int(time.Since(from).Seconds()))
	} else {
		// Both are in the past, calculate from relative to now
		fromStr = fmt.Sprintf("now-%ds", int(time.Since(from).Seconds()))
	}

	// Add filter to only include logs that have the container facet
	fullQuery := fmt.Sprintf("%s %s:*", query, containerFacet)

	req := FacetInfoRequest{
		FacetInfo: FacetInfoSpec{
			Metric:      "count",
			Limit:       maxAggregateLimit,
			Indexes:     []string{"*"},
			Time:        FacetTimeSpec{From: fromStr, To: toStr},
			Aggregation: "count",
			Search:      FacetSearchSpec{Query: fullQuery},
			Path:        containerFacet,
			TermSearch:  FacetTermSearchSpec{},
		},
	}

	return c.doFacetInfoRequest(ctx, url, req)
}

func (c *Client) doFacetInfoRequest(ctx context.Context, url string, req FacetInfoRequest) (*AggregateResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("DD-API-KEY", c.apiKey)
	httpReq.Header.Set("DD-APPLICATION-KEY", c.appKey)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("authentication failed: invalid API key or application key")
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("rate limited by DataDog API: try narrowing your query or waiting")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(respBody))
	}

	// Parse the v1 response
	var facetResp FacetInfoResponse
	if err := json.Unmarshal(respBody, &facetResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, string(respBody))
	}

	// Convert to AggregateResponse format for compatibility
	// Note: v1 API doesn't return timestamps, so we'll need to fetch those separately
	aggResp := &AggregateResponse{
		RawResponse: string(respBody),
	}

	facetPath := req.FacetInfo.Path
	for _, field := range facetResp.Result.Fields {
		aggResp.Data.Buckets = append(aggResp.Data.Buckets, Bucket{
			By:       map[string]string{facetPath: field.Field},
			Computes: map[string]float64{"c0": 0}, // No timestamp from v1 API
		})
	}

	return aggResp, nil
}

func (c *Client) doAggregateRequest(ctx context.Context, url string, req AggregateRequest) (*AggregateResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("DD-API-KEY", c.apiKey)
	httpReq.Header.Set("DD-APPLICATION-KEY", c.appKey)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("authentication failed: invalid API key or application key")
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("rate limited by DataDog API: try narrowing your query or waiting")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var aggResp AggregateResponse
	if err := json.Unmarshal(respBody, &aggResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Store raw response for debugging
	aggResp.RawResponse = string(respBody)

	return &aggResp, nil
}

// GetContainerLogs fetches the last N logs for a specific container.
func (c *Client) GetContainerLogs(ctx context.Context, baseQuery string, containerID string, from time.Time, to time.Time, limit int, containerFacet string) ([]LogData, error) {
	// Combine base query with container filter
	query := fmt.Sprintf("%s %s:%s", baseQuery, containerFacet, containerID)

	// Format "to" time
	toStr := "now"
	if !to.IsZero() && time.Since(to) >= time.Minute {
		toStr = to.Format(time.RFC3339)
	}

	url := fmt.Sprintf("https://api.%s/api/v2/logs/events/search", c.site)

	req := SearchRequest{
		Filter: FilterSpec{
			Query: query,
			From:  from.Format(time.RFC3339),
			To:    toStr,
		},
		Sort: "-timestamp",
		Page: PageSpec{
			Limit: limit,
		},
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("DD-API-KEY", c.apiKey)
	httpReq.Header.Set("DD-APPLICATION-KEY", c.appKey)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("authentication failed: invalid API key or application key")
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("rate limited by DataDog API: try narrowing your query or waiting")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var searchResp SearchResponse
	if err := json.Unmarshal(respBody, &searchResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return searchResp.Data, nil
}
