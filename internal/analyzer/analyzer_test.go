package analyzer

import (
	"testing"
	"time"

	"github.com/seanpile/podmortem/internal/datadog"
)

func TestFindDeadContainers_FiltersCorrectly(t *testing.T) {
	now := time.Now()
	containers := []datadog.ContainerInfo{
		{ID: "dead-1", LastSeen: now.Add(-10 * time.Minute)},
		{ID: "alive-1", LastSeen: now.Add(-2 * time.Minute)},
		{ID: "dead-2", LastSeen: now.Add(-20 * time.Minute)},
	}

	dead := FindDeadContainers(containers, 5*time.Minute)

	if len(dead) != 2 {
		t.Errorf("expected 2 dead containers, got %d", len(dead))
	}

	// Check that alive container is not included
	for _, c := range dead {
		if c.ID == "alive-1" {
			t.Error("alive container should not be in dead list")
		}
	}
}

func TestFindDeadContainers_SortsByLastSeenDescending(t *testing.T) {
	now := time.Now()
	containers := []datadog.ContainerInfo{
		{ID: "oldest-dead", LastSeen: now.Add(-60 * time.Minute)},
		{ID: "newest-dead", LastSeen: now.Add(-10 * time.Minute)},
		{ID: "middle-dead", LastSeen: now.Add(-30 * time.Minute)},
	}

	dead := FindDeadContainers(containers, 5*time.Minute)

	if len(dead) != 3 {
		t.Fatalf("expected 3 dead containers, got %d", len(dead))
	}

	// Should be sorted by LastSeen descending (newest dead first)
	expectedOrder := []string{"newest-dead", "middle-dead", "oldest-dead"}
	for i, expected := range expectedOrder {
		if dead[i].ID != expected {
			t.Errorf("position %d: expected %s, got %s", i, expected, dead[i].ID)
		}
	}
}

func TestFindDeadContainers_NoDeadContainers(t *testing.T) {
	now := time.Now()
	containers := []datadog.ContainerInfo{
		{ID: "alive-1", LastSeen: now.Add(-1 * time.Minute)},
		{ID: "alive-2", LastSeen: now.Add(-2 * time.Minute)},
	}

	dead := FindDeadContainers(containers, 5*time.Minute)

	if len(dead) != 0 {
		t.Errorf("expected 0 dead containers, got %d", len(dead))
	}
}

func TestFindDeadContainers_EmptyInput(t *testing.T) {
	dead := FindDeadContainers(nil, 5*time.Minute)

	if len(dead) != 0 {
		t.Errorf("expected 0 dead containers for nil input, got %d", len(dead))
	}
}

func TestConvertLogs(t *testing.T) {
	now := time.Now()
	logs := []datadog.LogData{
		{
			ID:   "1",
			Type: "log",
			Attributes: datadog.LogAttributes{
				Timestamp: now,
				Status:    "error",
				Message:   "Test error",
				Service:   "test-service",
				Host:      "test-host",
			},
		},
	}

	entries := ConvertLogs(logs)

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	e := entries[0]
	if e.Status != "error" {
		t.Errorf("expected status 'error', got '%s'", e.Status)
	}
	if e.Message != "Test error" {
		t.Errorf("expected message 'Test error', got '%s'", e.Message)
	}
	if e.Service != "test-service" {
		t.Errorf("expected service 'test-service', got '%s'", e.Service)
	}
}
