package ad

import (
	"context"
	"strings"
	"testing"
)

// usersExportFixtures retourne un jeu d'utilisateurs pour les tests d'export.
func usersExportFixtures() []*User {
	return []*User{
		{
			DN: "CN=Léa Martin,OU=Eleves,DC=EDUSYNC,DC=LOCAL", SAMAccountName: "l.martin",
			UserPrincipalName: "l.martin@EDUSYNC.LOCAL", DisplayName: "Martin Léa",
			GivenName: "Léa", SN: "Martin", Email: "lea.martin@edusync.local",
			OU: "OU=Eleves,DC=EDUSYNC,DC=LOCAL", Enabled: true,
		},
		{
			DN: "CN=Jean Durand,OU=Eleves,DC=EDUSYNC,DC=LOCAL", SAMAccountName: "j.durand",
			UserPrincipalName: "j.durand@EDUSYNC.LOCAL", DisplayName: "Durand Jean",
			GivenName: "Jean", SN: "Durand", Email: "jean.durand@edusync.local",
			OU: "OU=Eleves,DC=EDUSYNC,DC=LOCAL", Enabled: true,
		},
	}
}

func TestExportCSVBasique(t *testing.T) {
	p := &Pool{}
	out, err := p.ExportCSV(context.Background(), ExportParams{
		IncludeHeader: true,
		Separator:     ';',
		Fields:        []ExportField{FieldSAMAccountName, FieldDisplayName, FieldEmail},
		Users:         usersExportFixtures(),
	})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}

	lignes := strings.Split(strings.TrimRight(string(out), "\r\n"), "\r\n")
	if len(lignes) != 3 {
		t.Fatalf("lignes: attendu 3 (en-tête + 2), obtenu %d : %q", len(lignes), out)
	}
	if lignes[0] != "sAMAccountName;displayName;mail" {
		t.Errorf("en-tête: %q", lignes[0])
	}
	if !strings.Contains(lignes[1], "l.martin") || !strings.Contains(lignes[1], "Martin Léa") {
		t.Errorf("ligne 1: %q", lignes[1])
	}
}

func TestExportCSVSeparateurPersonnalise(t *testing.T) {
	p := &Pool{}
	out, err := p.ExportCSV(context.Background(), ExportParams{
		Separator: ',',
		Fields:    []ExportField{FieldSAMAccountName},
		Users:     usersExportFixtures(),
	})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	lignes := strings.Split(strings.TrimRight(string(out), "\r\n"), "\r\n")
	// Sans en-tête : 2 lignes, 1 champ chacune (la virgule ne doit pas
	// apparaître dans les données).
	if len(lignes) != 2 {
		t.Fatalf("lignes: attendu 2, obtenu %d : %q", len(lignes), out)
	}
	if strings.Contains(lignes[0], ",") {
		t.Errorf("donnée contenant une virgule non échappée: %q", lignes[0])
	}
}

func TestExportCSVSansUtilisateurErreur(t *testing.T) {
	p := &Pool{}
	if _, err := p.ExportCSV(context.Background(), ExportParams{
		Fields: []ExportField{FieldSAMAccountName},
	}); err == nil {
		t.Error("devrait refuser un export sans utilisateur")
	}
}

func TestExportValidateDefauts(t *testing.T) {
	p := ExportParams{Users: usersExportFixtures()}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if p.Separator != ';' {
		t.Errorf("séparateur par défaut: %q, attendu ';'", p.Separator)
	}
}

// Every column offered by the Export page must carry its value.
func TestExportCSVExtendedFields(t *testing.T) {
	out, err := (&Pool{}).ExportCSV(context.Background(), ExportParams{
		Fields: []ExportField{FieldTitle, FieldDepartment, FieldEmployeeID, FieldTelephone, FieldMobile, FieldPassword},
		Users:  []*User{{Title: "Élève", Department: "6eA", EmployeeID: "1234", Telephone: "0102030405", Mobile: "0601020304"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "Élève;6eA;1234;0102030405;0601020304;"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
