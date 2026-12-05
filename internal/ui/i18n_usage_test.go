package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestClesUtiliseesDefinies scans Go code and templates for literal i18n keys
// and checks each exists in both languages: a missing key shows up raw on
// screen ("compliance.titre"), which TestDictionnaireComplet cannot catch.
func TestClesUtiliseesDefinies(t *testing.T) {
	sources := map[string]*regexp.Regexp{
		"*.go":                       regexp.MustCompile(`Tr\([^,()]+(?:\([^)]*\))?,\s*"([a-z0-9_]+\.[a-z0-9_.]+)"`),
		"../../web/templates/*.html": regexp.MustCompile(`\btr \$?\.?[A-Za-z.]*\s+"([a-z0-9_]+\.[a-z0-9_.]+)"`),
	}
	for motif, re := range sources {
		fichiers, err := filepath.Glob(motif)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range fichiers {
			if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "i18n.go") {
				continue
			}
			contenu, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range re.FindAllStringSubmatch(string(contenu), -1) {
				cle := m[1]
				if strings.HasSuffix(cle, "_") { // dynamic suffix, e.g. "compliance.mfa_statut_"+statut
					continue
				}
				for _, langue := range []string{"fr", "en"} {
					if _, ok := messages[langue][cle]; !ok {
						t.Errorf("%s : clé %q absente en %s", f, cle, langue)
					}
				}
			}
		}
	}
}
