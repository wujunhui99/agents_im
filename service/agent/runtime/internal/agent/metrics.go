package agent

import "time"

// Metrics records runtime outcomes. Nil disables instrumentation.
type Metrics interface {
	RunFinished(status string, duration time.Duration)
	RunSkipped(reason string)
}
