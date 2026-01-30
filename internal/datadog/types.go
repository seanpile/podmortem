package datadog

import "time"

// SearchRequest represents a DataDog logs search request.
type SearchRequest struct {
	Filter FilterSpec `json:"filter"`
	Sort   string     `json:"sort"`
	Page   PageSpec   `json:"page"`
}

// FilterSpec defines the query filter for log search.
type FilterSpec struct {
	Query string `json:"query"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// PageSpec defines pagination parameters.
type PageSpec struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}

// SearchResponse represents a DataDog logs search response.
type SearchResponse struct {
	Data  []LogData `json:"data"`
	Links Links     `json:"links,omitempty"`
	Meta  Meta      `json:"meta,omitempty"`
}

// LogData represents a single log entry from DataDog.
type LogData struct {
	ID         string        `json:"id"`
	Type       string        `json:"type"`
	Attributes LogAttributes `json:"attributes"`
}

// LogAttributes contains the log entry details.
type LogAttributes struct {
	Timestamp  time.Time      `json:"timestamp"`
	Status     string         `json:"status"`
	Message    string         `json:"message"`
	Service    string         `json:"service,omitempty"`
	Host       string         `json:"host,omitempty"`
	Tags       []string       `json:"tags,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// Links contains pagination links.
type Links struct {
	Next string `json:"next,omitempty"`
}

// Meta contains response metadata.
type Meta struct {
	Page     PageMeta  `json:"page,omitempty"`
	Status   string    `json:"status,omitempty"`
	Warnings []Warning `json:"warnings,omitempty"`
}

// PageMeta contains pagination metadata.
type PageMeta struct {
	After string `json:"after,omitempty"`
}

// Warning represents an API warning.
type Warning struct {
	Code   string `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
	Title  string `json:"title,omitempty"`
}

// AggregateRequest represents a DataDog logs aggregate request.
type AggregateRequest struct {
	Compute []ComputeSpec      `json:"compute"`
	Filter  FilterSpec         `json:"filter"`
	GroupBy []GroupBySpec      `json:"group_by"`
	Page    *AggregatePageSpec `json:"page,omitempty"`
}

// ComputeSpec defines an aggregation computation.
type ComputeSpec struct {
	Aggregation string `json:"aggregation"`
	Type        string `json:"type,omitempty"`
	Metric      string `json:"metric,omitempty"`
}

// GroupBySpec defines a group by clause.
type GroupBySpec struct {
	Facet string       `json:"facet"`
	Limit int          `json:"limit,omitempty"`
	Sort  *GroupBySort `json:"sort,omitempty"`
	Type  string       `json:"type"`
}

// GroupBySort defines sorting for group by.
type GroupBySort struct {
	Aggregation string `json:"aggregation,omitempty"`
	Metric      string `json:"metric,omitempty"`
	Order       string `json:"order"`
	Type        string `json:"type,omitempty"`
}

// AggregatePageSpec defines pagination for aggregate requests.
type AggregatePageSpec struct {
	Cursor string `json:"cursor,omitempty"`
}

// FacetInfoRequest is the v1 API request format that DataDog UI uses.
type FacetInfoRequest struct {
	FacetInfo FacetInfoSpec `json:"facet_info"`
}

// FacetInfoSpec defines the facet query parameters.
type FacetInfoSpec struct {
	Metric      string              `json:"metric"`
	Limit       int                 `json:"limit"`
	Indexes     []string            `json:"indexes"`
	Time        FacetTimeSpec       `json:"time"`
	Aggregation string              `json:"aggregation"`
	Search      FacetSearchSpec     `json:"search"`
	Path        string              `json:"path"`
	TermSearch  FacetTermSearchSpec `json:"termSearch"`
}

type FacetTermSearchSpec struct {
	Query string `json:"query"`
}

// FacetTimeSpec defines the time range for facet queries.
type FacetTimeSpec struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// FacetSearchSpec defines the search query.
type FacetSearchSpec struct {
	Query string `json:"query"`
}

// FacetInfoResponse is the v1 API response format.
type FacetInfoResponse struct {
	Type      string           `json:"type"`
	RequestID string           `json:"requestId"`
	Status    string           `json:"status"`
	Elapsed   int              `json:"elapsed"`
	HitCount  int              `json:"hitCount"`
	Result    FacetInfoResult  `json:"result"`
}

// FacetInfoResult contains the facet results.
type FacetInfoResult struct {
	Fields []FacetField `json:"fields"`
}

// FacetField represents a single facet value with its count.
type FacetField struct {
	Field string `json:"field"`
	Value int    `json:"value"`
}

// AggregateResponse represents a DataDog logs aggregate response.
type AggregateResponse struct {
	Data        AggregateData `json:"data"`
	Meta        AggregateMeta `json:"meta,omitempty"`
	RawResponse string        `json:"-"` // For debugging
}

// AggregateData contains the aggregate response data.
type AggregateData struct {
	Buckets []Bucket `json:"buckets"`
}

// Bucket represents a single aggregation bucket.
type Bucket struct {
	By       map[string]string  `json:"by"`
	Computes map[string]float64 `json:"computes"`
}

// AggregateMeta contains aggregate response metadata.
type AggregateMeta struct {
	Page   AggregatePageMeta `json:"page,omitempty"`
	Status string            `json:"status,omitempty"`
}

// AggregatePageMeta contains pagination info for aggregates.
type AggregatePageMeta struct {
	After string `json:"after,omitempty"`
}
