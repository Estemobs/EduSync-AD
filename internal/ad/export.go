// Package ad fournit les données d'export : CSV et photos des comptes. La mise
// en page PDF (étiquettes, trombinoscope) est dans internal/label.
package ad

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// ExportField champ sélectionnable pour l'export.
type ExportField string

const (
	FieldSAMAccountName    ExportField = "sAMAccountName"
	FieldDisplayName       ExportField = "displayName"
	FieldGivenName         ExportField = "givenName"
	FieldSN                ExportField = "sn"
	FieldEmail             ExportField = "mail"
	FieldOU                ExportField = "ou"
	FieldUserPrincipalName ExportField = "userPrincipalName"
	FieldDescription       ExportField = "description"
	FieldEmployeeID        ExportField = "employeeID"
	FieldDepartment        ExportField = "department"
	FieldTitle             ExportField = "title"
	FieldTelephone         ExportField = "telephoneNumber"
	FieldMobile            ExportField = "mobile"
	FieldPassword          ExportField = "password" // jamais exporté
)

// AllExportFields liste tous les champs disponibles.
var AllExportFields = []ExportField{
	FieldSAMAccountName, FieldDisplayName, FieldGivenName, FieldSN,
	FieldEmail, FieldOU, FieldUserPrincipalName, FieldDescription,
	FieldEmployeeID, FieldDepartment, FieldTitle,
	FieldTelephone, FieldMobile, FieldPassword,
}

// ExportParams paramètres d'export.
type ExportParams struct {
	Fields        []ExportField
	IncludeHeader bool
	Separator     rune // ';' par défaut
	Users         []*User
}

// Validate vérifie les paramètres.
func (p *ExportParams) Validate() error {
	if len(p.Users) == 0 {
		return errors.New("ad: aucun utilisateur à exporter")
	}
	if p.Separator == 0 {
		p.Separator = ';'
	}
	return nil
}

// ExportCSV génère un CSV en mémoire.
func (p *Pool) ExportCSV(ctx context.Context, params ExportParams) ([]byte, error) {
	if err := params.Validate(); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	writer.Comma = params.Separator
	writer.UseCRLF = true

	// En-tête
	if params.IncludeHeader {
		header := make([]string, len(params.Fields))
		for i, f := range params.Fields {
			header[i] = string(f)
		}
		if err := writer.Write(header); err != nil {
			return nil, err
		}
	}

	// Données
	for _, u := range params.Users {
		row := make([]string, len(params.Fields))
		for i, f := range params.Fields {
			row[i] = p.getFieldValue(u, f)
		}
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// getFieldValue extrait la valeur d'un champ pour un utilisateur.
func (p *Pool) getFieldValue(u *User, field ExportField) string {
	switch field {
	case FieldSAMAccountName:
		return u.SAMAccountName
	case FieldDisplayName:
		return u.DisplayName
	case FieldGivenName:
		return u.GivenName
	case FieldSN:
		return u.SN
	case FieldEmail:
		return u.Email
	case FieldOU:
		return u.OU
	case FieldUserPrincipalName:
		return u.UserPrincipalName
	case FieldDescription:
		return u.Description
	case FieldEmployeeID:
		return u.EmployeeID
	case FieldDepartment:
		return u.Department
	case FieldTitle:
		return u.Title
	case FieldTelephone:
		return u.Telephone
	case FieldMobile:
		return u.Mobile
	default: // dont FieldPassword, jamais exporté
		return ""
	}
}

// UserPhotos returns the photos of the accounts below ou, by lowercase
// sAMAccountName: jpegPhoto (passport size) or else thumbnailPhoto.
func (p *Pool) UserPhotos(ctx context.Context, ou string) (map[string][]byte, error) {
	conn, err := p.Get(ctx)
	if err != nil {
		return nil, err
	}
	defer p.Put(conn)

	req := ldap.NewSearchRequest(ou, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(&(objectClass=user)(objectCategory=person)(|(jpegPhoto=*)(thumbnailPhoto=*)))",
		[]string{"sAMAccountName", "jpegPhoto", "thumbnailPhoto"}, nil)
	res, err := conn.SearchWithPaging(req, 100)
	if err != nil {
		return nil, fmt.Errorf("ad: lecture des photos dans %s: %w", ou, err)
	}
	photos := make(map[string][]byte, len(res.Entries))
	for _, e := range res.Entries {
		photo := e.GetRawAttributeValue("jpegPhoto")
		if len(photo) == 0 {
			photo = e.GetRawAttributeValue("thumbnailPhoto")
		}
		photos[strings.ToLower(e.GetAttributeValue("sAMAccountName"))] = photo
	}
	return photos, nil
}

// SortUsers trie les utilisateurs selon un champ.
func SortUsers(users []*User, field ExportField, asc bool) {
	sort.Slice(users, func(i, j int) bool {
		a, b := users[i], users[j]
		var av, bv string
		switch field {
		case FieldSAMAccountName:
			av, bv = a.SAMAccountName, b.SAMAccountName
		case FieldDisplayName:
			av, bv = a.DisplayName, b.DisplayName
		case FieldSN:
			av, bv = a.SN, b.SN
		case FieldGivenName:
			av, bv = a.GivenName, b.GivenName
		case FieldOU:
			av, bv = a.OU, b.OU
		default:
			av, bv = a.SAMAccountName, b.SAMAccountName
		}
		if asc {
			return strings.Compare(av, bv) < 0
		}
		return strings.Compare(av, bv) > 0
	})
}
