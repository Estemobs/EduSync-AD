package portal

import (
	"path/filepath"
	"testing"
	"time"
)

// nouveauStoreTest opens a store in a temporary directory.
func nouveauStoreTest(t *testing.T) *Store {
	t.Helper()
	store, err := OuvrirStore(filepath.Join(t.TempDir(), "portail.db"))
	if err != nil {
		t.Fatalf("opening the store: %v", err)
	}
	t.Cleanup(func() { _ = store.Fermer() })
	return store
}

// utilisateurTest is a test account.
func utilisateurTest() Utilisateur {
	return Utilisateur{
		DN:   "CN=Léa Martin,OU=Eleves,DC=college,DC=fr",
		SAM:  "l.martin",
		CN:   "Léa Martin",
		Mail: "lea.martin@college.fr",
	}
}

// TestStoreSchemaReprisTelQuel checks that the schema is the one expected by
// the Python version (two tables, same columns).
func TestStoreSchemaReprisTelQuel(t *testing.T) {
	store := nouveauStoreTest(t)
	for _, table := range []string{"codes", "demandes"} {
		var nom string
		err := store.db.QueryRow(
			"SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?",
			table).Scan(&nom)
		if err != nil || nom != table {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}

	colonnes := map[string][]string{}
	rows, err := store.db.Query("SELECT name FROM pragma_table_info('codes')")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var nom string
		if err := rows.Scan(&nom); err != nil {
			t.Fatal(err)
		}
		colonnes["codes"] = append(colonnes["codes"], nom)
	}
	attendues := []string{"id", "scope", "cible", "dn", "sam", "cn", "mail",
		"disabled", "salt", "digest", "expires_at", "attempts", "consumed"}
	if len(colonnes["codes"]) != len(attendues) {
		t.Fatalf("columns = %v", colonnes["codes"])
	}
	for i, attendu := range attendues {
		if colonnes["codes"][i] != attendu {
			t.Fatalf("column %d = %q, expected %q", i, colonnes["codes"][i], attendu)
		}
	}
}

// TestStoreCycleDeVieCode covers the issue, the verification, the cap on
// attempts and the single consumption of a code.
func TestStoreCycleDeVieCode(t *testing.T) {
	store := nouveauStoreTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	utilisateur := utilisateurTest()

	ticket, err := store.CreerCode(ScopeReinitialisation, "l.martin", utilisateur,
		"123456", 10, moment)
	if err != nil {
		t.Fatalf("CreerCode: %v", err)
	}
	if len(ticket) != 12 {
		t.Fatalf("ticket = %q", ticket)
	}

	// The code is never stored in clear text.
	var empreinte, sel []byte
	if err := store.db.QueryRow("SELECT digest, salt FROM codes WHERE id = ?",
		ticket).Scan(&empreinte, &sel); err != nil {
		t.Fatal(err)
	}
	if len(sel) != 16 || len(empreinte) != 32 {
		t.Fatalf("sel = %d octets, empreinte = %d octets", len(sel), len(empreinte))
	}
	if string(empreinte) == "123456" {
		t.Fatal("the code must never be stored in clear text")
	}

	// Wrong code: refused, but the attempt is counted.
	valide, raison, compte, err := store.VerifierCode(ticket, "000000", 5, moment)
	if err != nil || valide || raison != raisonCodeIncorrect || compte != nil {
		t.Fatalf("wrong code: %v %q %v %v", valide, raison, compte, err)
	}
	var tentatives int
	if err := store.db.QueryRow("SELECT attempts FROM codes WHERE id = ?",
		ticket).Scan(&tentatives); err != nil || tentatives != 1 {
		t.Fatalf("tentatives = %d (%v)", tentatives, err)
	}

	// Right code: accepted, without consumption.
	valide, raison, compte, err = store.VerifierCode(ticket, "123456", 5, moment)
	if err != nil || !valide || raison != raisonOK {
		t.Fatalf("right code: %v %q %v", valide, raison, err)
	}
	if compte == nil || compte.SAM != "l.martin" || compte.Mail != "lea.martin@college.fr" {
		t.Fatalf("account = %+v", compte)
	}

	// Consommation unique.
	consomme, err := store.ConsommerCode(ticket)
	if err != nil || !consomme {
		t.Fatalf("first use: %v %v", consomme, err)
	}
	if consomme, err = store.ConsommerCode(ticket); err != nil || consomme {
		t.Fatalf("second use: %v %v", consomme, err)
	}
	if valide, raison, _, _ = store.VerifierCode(ticket, "123456", 5, moment); valide ||
		raison != raisonConsomme {
		t.Fatalf("used code: %v %q", valide, raison)
	}
}

// TestStoreExpirationEtPlafond checks the expiry and the cap on
// attempts (the exhausted tickets are used up, they cannot be replayed).
func TestStoreExpirationEtPlafond(t *testing.T) {
	store := nouveauStoreTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	ticket, err := store.CreerCode(ScopeConsultation, "l.martin", utilisateurTest(),
		"111111", 10, moment)
	if err != nil {
		t.Fatal(err)
	}
	if valide, raison, _, _ := store.VerifierCode(ticket, "111111", 5,
		moment.Add(11*time.Minute)); valide || raison != raisonExpire {
		t.Fatalf("expired code: %v %q", valide, raison)
	}
	// Just before the deadline, it is still valid.
	if valide, raison, _, _ := store.VerifierCode(ticket, "111111", 5,
		moment.Add(9*time.Minute)); !valide || raison != raisonOK {
		t.Fatalf("valid code: %v %q", valide, raison)
	}

	ticket2, err := store.CreerCode(ScopeConsultation, "l.martin", utilisateurTest(),
		"222222", 10, moment)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, _, _, err := store.VerifierCode(ticket2, "000000", 2, moment); err != nil {
			t.Fatal(err)
		}
	}
	if valide, raison, _, _ := store.VerifierCode(ticket2, "222222", 2, moment); valide ||
		raison != raisonTropDeTentatives {
		t.Fatalf("limit: %v %q", valide, raison)
	}

	// An unknown ticket is never valid.
	if valide, raison, _, _ := store.VerifierCode("inconnu", "222222", 5, moment); valide ||
		raison != raisonInconnu {
		t.Fatalf("unknown ticket: %v %q", valide, raison)
	}
}

// TestStoreLimitationEnvois checks the rate-limit window per identifier.
func TestStoreLimitationEnvois(t *testing.T) {
	store := nouveauStoreTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if _, err := store.CreerCode(ScopeReinitialisation, "l.martin",
			utilisateurTest(), "123456", 10, moment.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	n, err := store.CompterCodesRecents("l.martin", moment.Add(time.Minute))
	if err != nil || n != 3 {
		t.Fatalf("recent codes = %d (%v)", n, err)
	}
	// Another identifier is not affected.
	if n, _ := store.CompterCodesRecents("j.durand", moment.Add(time.Minute)); n != 0 {
		t.Fatalf("recent codes = %d", n)
	}
	// In practice the limit covers the lifetime of the code (10 min) **and**
	// the sliding window (15 min), since the count is about the codes
	// not yet expired at the reference date, like `count_recent_codes`.
	if n, _ := store.CompterCodesRecents("l.martin",
		moment.Add((FenetreLimitationMinutes+10+1)*time.Minute)); n != 0 {
		t.Fatalf("recent codes outside the window = %d", n)
	}
}

// TestStoreDemandes covers the creation, reading, filtering and update
// of the status.
func TestStoreDemandes(t *testing.T) {
	store := nouveauStoreTest(t)
	moment := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	demande, err := store.CreerDemande(ProfilEleve, " Léa ", " Martin ",
		"lea.martin@college.fr", " 6e A ", "  nouvelle élève  ", moment)
	if err != nil {
		t.Fatalf("CreerDemande: %v", err)
	}
	if len(demande.ID) != 8 {
		t.Fatalf("request identifier = %q", demande.ID)
	}
	if demande.Prenom != "Léa" || demande.Nom != "Martin" || demande.Classe != "6e A" ||
		demande.Motif != "nouvelle élève" || demande.Statut != StatutEnAttente ||
		demande.CreatedAt != "2026-10-17T12:00:00+00:00" {
		t.Fatalf("request = %+v", demande)
	}

	relue, err := store.DemandeParID(demande.ID)
	if err != nil || relue == nil || *relue != *demande {
		t.Fatalf("read again = %+v (%v)", relue, err)
	}
	if absente, err := store.DemandeParID("inconnue"); err != nil || absente != nil {
		t.Fatalf("unknown request = %+v (%v)", absente, err)
	}

	if _, err := store.CreerDemande(ProfilPersonnel, "Jean", "Durand", "", "", "",
		moment.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	attentes, err := store.ListerDemandes(StatutEnAttente)
	if err != nil || len(attentes) != 2 {
		t.Fatalf("pending requests = %d (%v)", len(attentes), err)
	}
	// The newest first.
	if attentes[0].Nom != "Durand" {
		t.Fatalf("ordre = %v", attentes)
	}
	if toutes, _ := store.ListerDemandes(""); len(toutes) != 2 {
		t.Fatalf("all the requests = %d", len(toutes))
	}

	maj, err := store.DefinirStatutDemande(demande.ID, StatutApprouvee, "interface",
		"account created", moment.Add(2*time.Minute))
	if err != nil || maj == nil {
		t.Fatalf("DefinirStatutDemande: %v", err)
	}
	if maj.Statut != StatutApprouvee || maj.TraitePar != "interface" ||
		maj.Note != "account created" || maj.TraiteLe != "2026-10-17T12:02:00+00:00" {
		t.Fatalf("updated request = %+v", maj)
	}
	if attentes, _ := store.ListerDemandes(StatutEnAttente); len(attentes) != 1 {
		t.Fatalf("pending requests = %d", len(attentes))
	}
	if approuvees, _ := store.ListerDemandes(StatutApprouvee); len(approuvees) != 1 {
		t.Fatalf("approved requests = %d", len(approuvees))
	}
}

// TestStoreFermetureIdempotente checks that a double close does not panic
// and that a closed store refuses the writes.
func TestStoreFermetureIdempotente(t *testing.T) {
	store := nouveauStoreTest(t)
	if err := store.Fermer(); err != nil {
		t.Fatalf("Fermer: %v", err)
	}
	if err := store.Fermer(); err != nil {
		t.Fatalf("Fermer (2e): %v", err)
	}
	if _, err := store.CreerDemande(ProfilEleve, "Léa", "Martin", "", "", "",
		time.Now()); err == nil {
		t.Fatal("a closed store must refuse writes")
	}
	if _, err := store.ListerDemandes(""); err == nil {
		t.Fatal("a closed store must refuse reads")
	}
}
