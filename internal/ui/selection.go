package ui

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/estemobs/EduSync-AD/internal/ad"
)

const (
	// champSelection marks a form that carries the row selection of a
	// simulation table. Without it every row is kept (legacy clients).
	champSelection = "selection"
	// champLignes holds the index of each ticked row.
	champLignes = "lignes"
)

// lignesSelectionnees returns, for each of the n rows of a simulation table,
// whether it was ticked. Unticked checkboxes are not submitted, so a row is
// selected only when its index is present.
func lignesSelectionnees(r *http.Request, n int) ([]bool, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	sel := make([]bool, n)
	if r.Form.Get(champSelection) == "" {
		for i := range sel {
			sel[i] = true
		}
		return sel, nil
	}
	for _, v := range r.Form[champLignes] {
		i, err := strconv.Atoi(v)
		if err != nil || i < 0 || i >= n {
			return nil, fmt.Errorf("invalid row index %q", v)
		}
		sel[i] = true
	}
	return sel, nil
}

// aucuneLigneValide reports whether no row without error is selected,
// i.e. there is nothing to execute.
func aucuneLigneValide(erreurs []string, sel []bool) bool {
	for i, e := range erreurs {
		if e == "" && sel[i] {
			return false
		}
	}
	return true
}

// filtrerPlanMigration returns a copy of plan without the valid rows that
// were unticked. Error rows are kept so they are still reported.
func filtrerPlanMigration(plan *ad.MigrationPlan, sel []bool) *ad.MigrationPlan {
	out := &ad.MigrationPlan{Errors: plan.Errors}
	for i, row := range plan.Rows {
		if row.Error == "" && !sel[i] {
			continue
		}
		out.Rows = append(out.Rows, row)
		switch {
		case row.Error != "":
		case row.SourceOU == row.TargetOU:
			out.WillSkip++
		default:
			out.WillMove++
		}
	}
	out.Total = len(out.Rows)
	return out
}
