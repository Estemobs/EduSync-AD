package label

import (
	"fmt"
	"testing"
)

// The published figures are in docs/BENCHMARKS.md, with the command.

// A label with a QR code for each of 1,500 pupils.
func BenchmarkLabels1500(b *testing.B) {
	users := make([]map[string]any, 1500)
	for i := range users {
		users[i] = map[string]any{"nom_complet": fmt.Sprintf("Zoé Lefèvre %d", i), "identifiant": fmt.Sprintf("zlefevre%d", i)}
	}
	model := ModelePourChamps(true, nil, true)
	for b.Loop() {
		if _, pages, err := RendreEtiquettesPDF(users, model, nil); err != nil || pages < 2 {
			b.Fatalf("%d pages: %v", pages, err)
		}
	}
}
