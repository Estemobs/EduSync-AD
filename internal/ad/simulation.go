// Package ad implements the universal pattern Validate → Simulate → Execute → Audit
// for every AD write operation.
//
// The simulation mode is MANDATORY: no AD write can bypass the
// preview. The UI calls Simulate, shows the result, then
// calls Execute only when the user confirms.
package ad

import (
	"context"
	"errors"
	"fmt"
)

// OperationType identifies the type of operation for the audit.
type OperationType string

const (
	OpCreateUser      OperationType = "create_user"
	OpEnableUser      OperationType = "enable_user"
	OpDisableUser     OperationType = "disable_user"
	OpMoveUser        OperationType = "move_user"
	OpSetPassword     OperationType = "set_password"
	OpResetPassword   OperationType = "reset_password"
	OpAddToGroup      OperationType = "add_to_group"
	OpRemoveFromGroup OperationType = "remove_from_group"
	OpDeleteUser      OperationType = "delete_user"
	OpCreateGroup     OperationType = "create_group"
	OpDeleteGroup     OperationType = "delete_group"
	OpCreateOU        OperationType = "create_ou"
	OpDeleteOU        OperationType = "delete_ou"
	OpMigration       OperationType = "migration"
)

// Simulator is the simulation interface of every operation.
type Simulator interface {
	Validate() error
	Simulate(ctx context.Context) (*SimulateResult, error)
	Execute(ctx context.Context) error
	OperationType() OperationType
	TargetIdentifier() string // for the audit (DN, sAMAccountName, etc.)
}

// SimulationError is a simulation error (e.g. conflict, missing requirement).
type SimulationError struct {
	Message string
}

func (e *SimulationError) Error() string {
	return e.Message
}

// NewSimulationError creates a simulation error.
func NewSimulationError(msg string) *SimulationError {
	return &SimulationError{Message: msg}
}

// IsSimulationError tells whether an error is a simulation error.
func IsSimulationError(err error) bool {
	var se *SimulationError
	return errors.As(err, &se)
}

// Executor wraps the whole cycle Validate → Simulate → Execute → Audit.
type Executor struct {
	Pool   *Pool
	Audit  AuditLogger
	User   string // operator
	Domain string
}

// AuditLogger is the minimal logging interface.
type AuditLogger interface {
	LogEntry(entry AuditEntry) error
}

// AuditEntry is a log entry (subset of internal/audit).
type AuditEntry struct {
	Timestamp     string
	ActionType    string
	Compte        string
	OUSource      string
	OUDestination string
	Resultat      string
	SessionID     string
	Simulation    bool
	Detail        string
	Utilisateur   string
	Domaine       string
}

// Run executes the whole cycle.
func (e *Executor) Run(ctx context.Context, sim Simulator) error {
	// 1. Validate
	if err := sim.Validate(); err != nil {
		return err
	}

	// 2. Simulate
	result, err := sim.Simulate(ctx)
	if err != nil {
		return err
	}
	if !result.WouldSucceed {
		return NewSimulationError(result.Error)
	}

	// 3. Execute
	if err := sim.Execute(ctx); err != nil {
		// Log the execution failure
		if e.Audit != nil {
			_ = e.Audit.LogEntry(AuditEntry{
				ActionType:  string(sim.OperationType()),
				Compte:      sim.TargetIdentifier(),
				Resultat:    "echec",
				Detail:      fmt.Sprintf("Execute failed: %v", err),
				Utilisateur: e.User,
				Domaine:     e.Domain,
			})
		}
		return err
	}

	// 4. Audit (success)
	if e.Audit != nil {
		_ = e.Audit.LogEntry(AuditEntry{
			ActionType:  string(sim.OperationType()),
			Compte:      sim.TargetIdentifier(),
			Resultat:    "succes",
			Detail:      result.Changes[len(result.Changes)-1], // last action
			Utilisateur: e.User,
			Domaine:     e.Domain,
		})
	}

	return nil
}

// RunWithSimulatedResult lets the UI show the simulation, then
// call Execute separately (pattern used by HTMX).
//
// UI usage:
//  1. POST /api/simulate → returns SimulateResult
//  2. The user confirms
//  3. POST /api/execute → calls Execute only
func (e *Executor) RunWithSimulatedResult(ctx context.Context, sim Simulator, alreadySimulated bool, result *SimulateResult) error {
	if !alreadySimulated {
		// 1. Validate
		if err := sim.Validate(); err != nil {
			return err
		}
		// 2. Simulate
		r, err := sim.Simulate(ctx)
		if err != nil {
			return err
		}
		if !r.WouldSucceed {
			return NewSimulationError(r.Error)
		}
		*result = *r
		return nil // the UI shows the result and waits for a confirmation
	}

	// 3. Execute (already simulated)
	if err := sim.Execute(ctx); err != nil {
		if e.Audit != nil {
			_ = e.Audit.LogEntry(AuditEntry{
				ActionType:  string(sim.OperationType()),
				Compte:      sim.TargetIdentifier(),
				Resultat:    "echec",
				Detail:      fmt.Sprintf("Execute failed: %v", err),
				Utilisateur: e.User,
				Domaine:     e.Domain,
			})
		}
		return err
	}

	// 4. Audit
	if e.Audit != nil {
		_ = e.Audit.LogEntry(AuditEntry{
			ActionType:  string(sim.OperationType()),
			Compte:      sim.TargetIdentifier(),
			Resultat:    "succes",
			Detail:      result.Changes[len(result.Changes)-1],
			Utilisateur: e.User,
			Domaine:     e.Domain,
		})
	}

	return nil
}
