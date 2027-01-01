// Package progress provides progress tracking and cancellation for the
// mass operations (import, migration, password reset, departures).
//
// Each long operation exposes a cancellable context: the UI can ask to
// stop at any time and the progress can be read in real time
// over HTTP (HTMX polling).
package progress

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Statut describes the state of an operation.
type Statut string

const (
	StatutEnCours Statut = "en_cours"
	StatutTermine Statut = "termine"
	StatutAnnule  Statut = "annule"
	StatutEchec   Statut = "echec"
)

// Operation describes a mass operation in progress or finished.
type Operation struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"` // import, migration, password, departs
	Statut    Statut    `json:"statut"`
	Total     int       `json:"total"`
	Actuel    int       `json:"actuel"`
	Pourcent  int       `json:"pourcent"`
	Message   string    `json:"message"`
	DemarreLe time.Time `json:"demarre_le"`
	TermineLe time.Time `json:"termine_le,omitempty"`
	Erreur    string    `json:"erreur,omitempty"`
}

// Tracker follows all the mass operations. Thread-safe.
type Tracker struct {
	mu          sync.Mutex
	operations  map[string]*Operation
	nextID      int
	annulations map[string]context.CancelFunc // cancellation functions by ID
}

// NewTracker creates an empty tracker.
func NewTracker() *Tracker {
	return &Tracker{
		operations:  make(map[string]*Operation),
		annulations: make(map[string]context.CancelFunc),
	}
}

// NouvelID registers a new operation and returns its unique
// identifier and a cancellable context tied to it.
func (t *Tracker) NouvelID(typeOp string) (string, context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.nextID++
	id := fmt.Sprintf("op-%d", t.nextID)

	ctx, cancel := context.WithCancel(context.Background())
	t.annulations[id] = cancel

	t.operations[id] = &Operation{
		ID:        id,
		Type:      typeOp,
		Statut:    StatutEnCours,
		DemarreLe: time.Now(),
	}

	return id, ctx
}

// Annuler asks to cancel an operation. Returns false if the ID is
// unknown or if the operation is already finished.
func (t *Tracker) Annuler(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	op, ok := t.operations[id]
	if !ok || op.Statut != StatutEnCours {
		return false
	}

	if cancel, ok := t.annulations[id]; ok {
		cancel()
		delete(t.annulations, id)
	}
	op.Statut = StatutAnnule
	op.TermineLe = time.Now()
	return true
}

// MiseAJour moves an operation one step forward. Returns false if the ID is
// unknown or if the operation is no longer in progress.
func (t *Tracker) MiseAJour(id string, actuel int, message string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	op, ok := t.operations[id]
	if !ok || op.Statut != StatutEnCours {
		return false
	}

	op.Actuel = actuel
	if op.Total > 0 {
		op.Pourcent = actuel * 100 / op.Total
	}
	if message != "" {
		op.Message = message
	}
	return true
}

// Terminer marks an operation as finished (success or failure).
func (t *Tracker) Terminer(id string, succes bool, message, erreur string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	op, ok := t.operations[id]
	if !ok {
		return
	}

	if succes {
		op.Statut = StatutTermine
	} else {
		op.Statut = StatutEchec
	}
	op.Message = message
	op.Erreur = erreur
	op.TermineLe = time.Now()
	if cancel, ok := t.annulations[id]; ok {
		cancel()
		delete(t.annulations, id)
	}
}

// Get returns the operation matching the ID, or nil.
func (t *Tracker) Get(id string) *Operation {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.operations[id]
}

// Liste returns all the operations (newest first).
func (t *Tracker) Liste() []*Operation {
	t.mu.Lock()
	defer t.mu.Unlock()

	liste := make([]*Operation, 0, len(t.operations))
	for _, op := range t.operations {
		liste = append(liste, op)
	}

	// Sort: newest first.
	for i := 0; i < len(liste); i++ {
		for j := i + 1; j < len(liste); j++ {
			if liste[j].DemarreLe.After(liste[i].DemarreLe) {
				liste[i], liste[j] = liste[j], liste[i]
			}
		}
	}
	return liste
}

// Annulable tells whether the context of the operation was cancelled.
func Annulable(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

var _ = fmt.Sprintf // used for the operation identifier
