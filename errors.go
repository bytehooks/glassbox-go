package glassbox

import (
	"encoding/json"
	"fmt"
)

// APIError is a non-2xx response from the GlassBox API.
type APIError struct {
	StatusCode int
	Message    string
	Body       json.RawMessage
}

func (e *APIError) Error() string {
	return fmt.Sprintf("glassbox: api error (%d): %s", e.StatusCode, e.Message)
}

// SandboxFailedError is returned by WaitUntilRunning when the sandbox fails or is
// removed before it runs.
type SandboxFailedError struct {
	Status    SandboxStatus
	LastError string
}

func (e *SandboxFailedError) Error() string {
	if e.LastError == "" {
		return fmt.Sprintf("glassbox: sandbox %s", e.Status)
	}
	return fmt.Sprintf("glassbox: sandbox %s: %s", e.Status, e.LastError)
}

// ExecFailedError is returned by ExecStream when the command could not run to the end
// (for example it timed out).
type ExecFailedError struct {
	Message string
}

func (e *ExecFailedError) Error() string { return "glassbox: exec failed: " + e.Message }
