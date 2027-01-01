package webhooks

import "fmt"

// ErreurWebhooks is a business error fit for display (message already in French).
type ErreurWebhooks struct{ Message string }

// Error implements error.
func (e *ErreurWebhooks) Error() string { return e.Message }

// nouvelleErreurWebhooks builds a business error.
func nouvelleErreurWebhooks(format string, args ...any) *ErreurWebhooks {
	return &ErreurWebhooks{Message: fmt.Sprintf(format, args...)}
}
