package analyzer

import (
	"sort"
	"time"

	"github.com/seanpile/podmortem/internal/datadog"
)

// FindDeadContainers filters containers to those without recent activity (relative to now).
func FindDeadContainers(containers []datadog.ContainerInfo, threshold time.Duration) []datadog.ContainerInfo {
	return FindDeadContainersAt(containers, threshold, time.Now())
}

// FindDeadContainersAt filters containers to those without recent activity relative to a reference time.
func FindDeadContainersAt(containers []datadog.ContainerInfo, threshold time.Duration, referenceTime time.Time) []datadog.ContainerInfo {
	var dead []datadog.ContainerInfo

	for _, c := range containers {
		if referenceTime.Sub(c.LastSeen) > threshold {
			dead = append(dead, c)
		}
	}

	// Sort by LastSeen descending (most recently dead first)
	sort.Slice(dead, func(i, j int) bool {
		return dead[i].LastSeen.After(dead[j].LastSeen)
	})

	return dead
}

// ConvertLogs converts DataDog log data to LogEntry format.
func ConvertLogs(logs []datadog.LogData) []LogEntry {
	entries := make([]LogEntry, 0, len(logs))
	for _, log := range logs {
		entries = append(entries, LogEntry{
			Timestamp: log.Attributes.Timestamp,
			Status:    log.Attributes.Status,
			Message:   log.Attributes.Message,
			Service:   log.Attributes.Service,
			Host:      log.Attributes.Host,
		})
	}
	return entries
}
