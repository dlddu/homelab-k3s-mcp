package mcp

import (
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

func TestCreateTrackerDropsUnansweredCreatesAfterAnHour(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tracker := &createTracker{now: func() time.Time { return now }}
	tracker.add("worker", "claude-code", now)

	if got := tracker.report(); len(got) != 1 {
		t.Fatalf("pendingCreates = %v, want the unanswered create still listed", got)
	}

	now = now.Add(time.Hour + time.Minute)
	if got := tracker.report(); len(got) != 0 {
		t.Fatalf("pendingCreates = %v, want the unanswered create dropped about an hour after it started", got)
	}
}

func TestCreateTrackerKeepsFinishedCreateForFifteenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tracker := &createTracker{now: func() time.Time { return now }}
	entry := tracker.add("worker", "claude-code", now)
	tracker.finish(entry, &sessionplatform.Session{ID: "s-late"}, nil, nil)

	got := tracker.report()
	if len(got) != 1 {
		t.Fatalf("pendingCreates = %v, want the finished create listed", got)
	}
	item, _ := got[0].(map[string]any)
	if item["state"] != "created" {
		t.Fatalf("state = %v, want created", item["state"])
	}
	if finishedAt, _ := item["finishedAt"].(string); finishedAt == "" {
		t.Fatalf("pendingCreates entry = %v, want a finishedAt timestamp", item)
	} else if _, err := time.Parse(time.RFC3339, finishedAt); err != nil {
		t.Fatalf("finishedAt = %q, want an RFC3339 timestamp", finishedAt)
	}

	now = now.Add(15*time.Minute + time.Minute)
	if got := tracker.report(); len(got) != 0 {
		t.Fatalf("pendingCreates = %v, want the finished create dropped 15 minutes after it ended", got)
	}
}
