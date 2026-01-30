package analyzer

import "time"

// LogEntry represents a simplified log entry for analysis.
type LogEntry struct {
	Timestamp time.Time
	Status    string
	Message   string
	Service   string
	Host      string
}

// Container represents a container with its log history.
type Container struct {
	ID        string
	LogCount  int
	FirstSeen time.Time
	LastSeen  time.Time
	LastLogs  []LogEntry
	IsDead    bool
}
