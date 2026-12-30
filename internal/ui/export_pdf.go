package ui

import (
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/label"
)

// champsEtiquette maps the fields ticked on the Export page to label fields,
// without duplicates. Fields that do not fit on a label are left out.
func champsEtiquette(fields []ad.ExportField) []string {
	names := map[ad.ExportField]string{
		ad.FieldDisplayName:    "nom_complet",
		ad.FieldGivenName:      "nom_complet",
		ad.FieldSN:             "nom_complet",
		ad.FieldSAMAccountName: "identifiant",
		ad.FieldEmail:          "mail",
		ad.FieldOU:             "classe",
	}
	ticked := map[string]bool{}
	for _, f := range fields {
		ticked[names[f]] = true
	}
	var out []string
	for _, name := range []string{"nom_complet", "identifiant", "classe", "mail"} {
		if ticked[name] {
			out = append(out, name)
		}
	}
	return out
}

// lignesExport turns accounts into rows for the PDF engine, sorted by name.
func lignesExport(users []*ad.User) []map[string]any {
	ad.SortUsers(users, ad.FieldDisplayName, true)
	rows := make([]map[string]any, 0, len(users))
	for _, u := range users {
		name := u.DisplayName
		if name == "" {
			name = strings.TrimSpace(u.GivenName + " " + u.SN)
		}
		if name == "" {
			name = u.SAMAccountName
		}
		rows = append(rows, label.BuildLigneExport(map[string]any{
			"dn": u.DN, "sam": u.SAMAccountName, "cn": name,
			"givenName": u.GivenName, "sn": u.SN, "mail": u.Email,
		}))
	}
	return rows
}
