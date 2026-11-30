// Package clock is the system implementation of the application Clock port.
package clock

import "time"

// System reports the wall clock; use cases convert the result to UTC before
// stamping a message.
type System struct{}

// New builds the system clock.
func New() System { return System{} }

// Now returns the current local time.
func (System) Now() time.Time { return time.Now() }
