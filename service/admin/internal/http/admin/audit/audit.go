// Package audit records admin-console configuration reads.
//
// The admin console has no audit table; this package emits one structured JSON
// line per access instead of adding a database migration. Secret values are
// never accepted by Event, so a caller cannot accidentally log one.
package audit

import (
	"encoding/json"
	"io"
	"log"
	"time"
)

// Event is one admin configuration access record.
type Event struct {
	AdminUser string `json:"admin_user"`
	Action    string `json:"action"`
	Resource  string `json:"resource"`
	Name      string `json:"name,omitempty"`
	IP        string `json:"ip"`
	Timestamp string `json:"timestamp"`
	Outcome   string `json:"outcome"`
	// Error is a safe, value-free message (never Secret data).
	Error string `json:"error,omitempty"`
}

// Recorder writes structured audit lines.
type Recorder struct {
	printf func(format string, args ...any)
}

// NewRecorder writes through the standard logger, so the gateway's redacting
// logger and Loki pipeline pick the line up like any other service log.
func NewRecorder() *Recorder {
	return &Recorder{printf: log.Printf}
}

// NewRecorderTo writes to an explicit writer (tests).
func NewRecorderTo(w io.Writer) *Recorder {
	return &Recorder{printf: log.New(w, "", 0).Printf}
}

// Record emits one audit line. A nil recorder is a no-op so tests can omit it.
func (r *Recorder) Record(event Event) {
	if r == nil {
		return
	}
	if event.Timestamp == "" {
		event.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if event.Outcome == "" {
		event.Outcome = "ok"
	}
	payload, err := json.Marshal(event)
	if err != nil {
		// Event only contains strings, so this is unreachable; keep the audit
		// path non-fatal instead of turning a read into a 500.
		return
	}
	r.printf("admin_config_audit %s", payload)
}
