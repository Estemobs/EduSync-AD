package ui

import (
	"bytes"
	"encoding/csv"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/label"
)

// Sources of a handout: the mass operation whose accounts are exported.
const (
	handoutUsers     = "users"
	handoutPassword  = "password"
	handoutMigration = "migration"
)

// handoutRow describes one account just processed. The new password is empty
// after a migration, which does not change it.
func handoutRow(dn, sam, fullName, password string) map[string]any {
	if fullName == "" {
		fullName = sam
	}
	row := label.BuildLigneExport(map[string]any{"dn": dn, "sam": sam, "cn": fullName})
	row["mot_de_passe"] = password
	return row
}

// setHandout replaces the accounts that the result page of source can export.
// They hold clear-text passwords: they stay in the memory of the session,
// until the next successful operation of the same kind or the sign-out.
func (s *Server) setHandout(sid, source string, rows []map[string]any) {
	if len(rows) == 0 {
		return // a run without success keeps the previous passwords available
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sid]
	if !ok {
		return
	}
	if sess.Handouts == nil {
		sess.Handouts = map[string][]map[string]any{}
	}
	sess.Handouts[source] = rows
}

// handoutFields returns the fields to export, without the password column
// when the operation did not set any.
func handoutFields(source string) []string {
	fields := []string{"nom_complet", "identifiant", "classe"}
	if source != handoutMigration {
		fields = append(fields, "mot_de_passe")
	}
	return fields
}

// exportHandout sends the accounts just processed as a CSV file or as labels.
func (s *Server) exportHandout(w http.ResponseWriter, r *http.Request, sess *session) {
	langue := s.langue(r)
	source := r.FormValue("source")
	s.mu.Lock()
	rows := sess.Handouts[source]
	s.mu.Unlock()
	if len(rows) == 0 {
		s.erreur(w, Tr(langue, "handout.empty"))
		return
	}
	fields := handoutFields(source)

	var data []byte
	var err error
	action, name, contentType := "export_csv", "comptes_", "text/csv; charset=utf-8"
	extension := ".csv"
	if r.FormValue("format") == "labels" {
		action, name, contentType, extension = "export_etiquettes", "etiquettes_", "application/pdf", ".pdf"
		data, err = handoutLabels(langue, rows, fields)
	} else {
		data, err = handoutCSV(langue, rows, fields)
	}
	if err != nil {
		s.erreur(w, Tr(langue, "erreur.export")+": "+err.Error())
		return
	}
	s.journaliseExport(sess, action, "accounts just processed ("+source+")", len(rows), len(fields))

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+time.Now().Format("20060102-1504")+extension+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func handoutCSV(langue string, rows []map[string]any, fields []string) ([]byte, error) {
	var buf bytes.Buffer
	// UTF-8 BOM: Excel (Windows) then opens the accents correctly.
	buf.WriteString("\xEF\xBB\xBF")
	out := csv.NewWriter(&buf)
	out.Comma = ';'
	out.UseCRLF = true
	record := make([]string, len(fields))
	for i, f := range fields {
		record[i] = Tr(langue, "handout."+f)
	}
	if err := out.Write(record); err != nil {
		return nil, err
	}
	for _, row := range rows {
		for i, f := range fields {
			record[i], _ = row[f].(string)
			// A name from an imported file must not run as a formula. The
			// password stays exact: generated ones never start like this.
			if f != "mot_de_passe" && record[i] != "" && strings.ContainsRune("=+-@\t\r", rune(record[i][0])) {
				record[i] = "'" + record[i]
			}
		}
		if err := out.Write(record); err != nil {
			return nil, err
		}
	}
	out.Flush()
	return buf.Bytes(), out.Error()
}

// handoutLabels renders one label per account. The username and the password
// are named, because nothing else tells them apart on a printed label.
func handoutLabels(langue string, rows []map[string]any, fields []string) ([]byte, error) {
	model := label.ModelePourChamps(false, fields, false)
	named := make([]map[string]any, len(rows))
	for i, row := range rows {
		named[i] = maps.Clone(row)
		for _, f := range []string{"identifiant", "mot_de_passe"} {
			value, _ := row[f].(string)
			named[i][f] = Tr(langue, "handout."+f) + ": " + value
		}
	}
	for i := range model.Elements {
		if model.Elements[i].Field == "mot_de_passe" {
			model.Elements[i].Font = "Courier" // tells l, 1, O and 0 apart
		}
	}
	data, _, err := label.RendreEtiquettesPDF(named, model, nil)
	return data, err
}
