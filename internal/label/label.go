// Package label implements the advanced labels & photo directories (M24).
//
// Four additions compared to the v1 export (M6):
//
//  1. Label template editor: free positioning of the fields (in mm from
//     the top-left corner of the label), font, size, colour, alignment,
//     QR code and photo; each template is a reusable JSON document that
//     can be modified then saved again.
//  2. Built-in templates: Avery L7160 (21 labels) and L7163
//     (14 labels), geometry taken from core/export.py to stay
//     identical in print, plus an 85 × 55 mm badge and an 85 × 54 mm
//     business card.
//  3. Photo directory: photo + name grid on A4 or A3, PDF export, AD photo
//     (jpegPhoto/thumbnailPhoto) or placeholder.
//  4. Sending a label by mail: see the internal/mailer package.
//
// The format of `label_templates.json` is **strictly identical** to that of
// the Python version (src/edusync_ad/core/label_studio.py): round trip
// checked both ways.
package label

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // registers the JPEG decoder for image.DecodeConfig
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"
	"github.com/jung-kurt/gofpdf/v2"

	"github.com/estemobs/EduSync-AD/internal/config"
)

const (
	// NomFichier is the name of the custom template file.
	NomFichier = "label_templates.json"
	// EpsMM is the rounding tolerance for the overflow checks.
	EpsMM = 0.1
	// PoliceMinPT is the minimum font size when shrinking automatically.
	PoliceMinPT = 4.0
)

// TaillePagesMM ties a page name to its dimensions (mm).
var TaillePagesMM = map[string][2]float64{
	"A4": {210.0, 297.0},
	"A3": {297.0, 420.0},
}

var (
	reID      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	reCouleur = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	reNonID   = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// TypesElement catalogs the element types of a label.
var TypesElement = map[string]string{
	"texte":    "Field (varies per account)",
	"statique": "Fixed text (logo, school…)",
	"photo":    "ID photo",
	"qr":       "QR code",
}

// Alignements ties the French names to the reportlab/gofpdf values.
var Alignements = map[string]string{"gauche": "left", "centre": "center", "droite": "right"}

// Polices lists the "core" fonts available without an external file.
var Polices = []string{
	"Helvetica",
	"Helvetica-Bold",
	"Helvetica-Oblique",
	"Times-Roman",
	"Times-Bold",
	"Courier",
}

// ChampsExport lists the fields available for the export (CSV and labels).
// The keys are identical to core/export.py.
var ChampsExport = map[string]string{
	"identifiant":  "Identifier",
	"nom_complet":  "Full name",
	"prenom":       "First name",
	"nom":          "Last name",
	"classe":       "Class / OU",
	"mail":         "Email address",
	"etat":         "Status (active/disabled)",
	"mot_de_passe": "Password",
}

// EntetesExportHistoriques maps the French headers written by earlier
// versions to their keys, so that existing exports remain readable.
var EntetesExportHistoriques = map[string]string{
	"Identifiant":            "identifiant",
	"Nom complet":            "nom_complet",
	"Prénom":                 "prenom",
	"Nom":                    "nom",
	"Classe / OU":            "classe",
	"Adresse mail":           "mail",
	"État (actif/désactivé)": "etat",
	"Mot de passe":           "mot_de_passe",
}

// ThemeCouleur describes a label colour theme.
type ThemeCouleur struct {
	Key      string
	Nom      string
	FondHex  string
	TexteHex string
}

// ThemesCouleur mirrors LABEL_COLOR_THEMES of core/export.py.
var ThemesCouleur = map[string]ThemeCouleur{
	"bleu":   {Key: "bleu", Nom: "Blue", FondHex: "#DCEBFC", TexteHex: "#1B4F91"},
	"vert":   {Key: "vert", Nom: "Green", FondHex: "#E1F5E9", TexteHex: "#1E6B3C"},
	"jaune":  {Key: "jaune", Nom: "Yellow", FondHex: "#FEF6DC", TexteHex: "#8A6D1D"},
	"corail": {Key: "corail", Nom: "Coral", FondHex: "#FDE7E4", TexteHex: "#B23A2E"},
	"gris":   {Key: "gris", Nom: "Grey", FondHex: "#ECECEC", TexteHex: "#333333"},
}

// ThemeParDefaut is the theme used by the built-in templates.
const ThemeParDefaut = "bleu"

// FormatAvery describes the geometry of an Avery format (see core/export.py).
type FormatAvery struct {
	Key             string
	Nom             string
	LargeurMM       float64
	HauteurMM       float64
	Colonnes        int
	Lignes          int
	MargeGaucheMM   float64
	MargeHautMM     float64
	PasHorizontalMM float64
	PasVerticalMM   float64
}

// ParPlanche returns the number of labels per sheet.
func (f FormatAvery) ParPlanche() int { return f.Colonnes * f.Lignes }

// FormatsAvery mirrors LABEL_FORMATS of core/export.py.
var FormatsAvery = map[string]FormatAvery{
	"avery_l7160": {
		Key: "avery_l7160", Nom: "Avery L7160 — 21 labels/sheet (63.5 × 38.1 mm)",
		LargeurMM: 63.5, HauteurMM: 38.1, Colonnes: 3, Lignes: 7,
		MargeGaucheMM: 7.5, MargeHautMM: 15.5, PasHorizontalMM: 66.0, PasVerticalMM: 38.1,
	},
	"avery_l7163": {
		Key: "avery_l7163", Nom: "Avery L7163 — 14 labels/sheet, wide format (99.1 × 38.1 mm)",
		LargeurMM: 99.1, HauteurMM: 38.1, Colonnes: 2, Lignes: 7,
		MargeGaucheMM: 3.5, MargeHautMM: 15.2, PasHorizontalMM: 103.0, PasVerticalMM: 38.1,
	},
}

// Planche describes a printable sheet: page + label grid.
type Planche struct {
	Key             string
	Nom             string
	Page            string // "A4" | "A3"
	LargeurMM       float64
	HauteurMM       float64
	Colonnes        int
	Lignes          int
	MargeGaucheMM   float64
	MargeHautMM     float64
	PasHorizontalMM float64
	PasVerticalMM   float64
}

// ParPlanche returns the number of labels per sheet.
func (p Planche) ParPlanche() int { return p.Colonnes * p.Lignes }

// PageWidthMM returns the page width in mm.
func (p Planche) PageWidthMM() float64 { return TaillePagesMM[p.Page][0] }

// PageHeightMM returns the page height in mm.
func (p Planche) PageHeightMM() float64 { return TaillePagesMM[p.Page][1] }

// LabelSizeMM returns the size of a label (width, height) in mm.
func (p Planche) LabelSizeMM() (float64, float64) { return p.LargeurMM, p.HauteurMM }

// OriginLabel returns the top-left corner of a label (mm from the
// top-left corner of the page).
func (p Planche) OriginLabel(row, col int) (float64, float64) {
	return p.MargeGaucheMM + float64(col)*p.PasHorizontalMM,
		p.MargeHautMM + float64(row)*p.PasVerticalMM
}

// Validate checks the consistency of the sheet (messages in French, like Python).
func (p Planche) Validate() []string {
	var erreurs []string
	if _, ok := TaillePagesMM[p.Page]; !ok {
		return []string{fmt.Sprintf("Sheet \"%s\": unknown page \"%s\" (A4 or A3).", p.Key, p.Page)}
	}
	if p.Colonnes < 1 || p.Lignes < 1 {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": the grid must have at least 1 column and 1 row.", p.Key))
	}
	if p.LargeurMM <= 0 || p.HauteurMM <= 0 {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": invalid label dimensions.", p.Key))
	}
	if p.MargeGaucheMM < 0 || p.MargeHautMM < 0 {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": negative margins.", p.Key))
	}
	if p.PasHorizontalMM+EpsMM < p.LargeurMM {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": horizontal pitch < label width (overlap).", p.Key))
	}
	if p.PasVerticalMM+EpsMM < p.HauteurMM {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": vertical pitch < label height (overlap).", p.Key))
	}
	usedW := p.MargeGaucheMM + float64(p.Colonnes-1)*p.PasHorizontalMM + p.LargeurMM
	if usedW > p.PageWidthMM()+EpsMM {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": overflows in width (%.1f mm > %.0f mm).", p.Key, usedW, p.PageWidthMM()))
	}
	usedH := p.MargeHautMM + float64(p.Lignes-1)*p.PasVerticalMM + p.HauteurMM
	if usedH > p.PageHeightMM()+EpsMM {
		erreurs = append(erreurs, fmt.Sprintf("Sheet \"%s\": overflows in height (%.1f mm > %.0f mm).", p.Key, usedH, p.PageHeightMM()))
	}
	return erreurs
}

// Planches lists all the available sheets (Avery + badge + card).
var Planches = construirePlanches()

func construirePlanches() map[string]*Planche {
	out := make(map[string]*Planche, len(FormatsAvery)+2)
	for cle, f := range FormatsAvery {
		out[cle] = &Planche{
			Key: cle, Nom: f.Nom, Page: "A4",
			LargeurMM: f.LargeurMM, HauteurMM: f.HauteurMM,
			Colonnes: f.Colonnes, Lignes: f.Lignes,
			MargeGaucheMM: f.MargeGaucheMM, MargeHautMM: f.MargeHautMM,
			PasHorizontalMM: f.PasHorizontalMM, PasVerticalMM: f.PasVerticalMM,
		}
	}
	out["badge_85x55"] = &Planche{
		Key: "badge_85x55", Nom: "Badge holder badge — 85 × 55 mm (8 per sheet)",
		Page: "A4", LargeurMM: 85.0, HauteurMM: 55.0, Colonnes: 2, Lignes: 4,
		MargeGaucheMM: 10.0, MargeHautMM: 15.0, PasHorizontalMM: 92.0, PasVerticalMM: 62.0,
	}
	out["carte_85x54"] = &Planche{
		Key: "carte_85x54", Nom: "Business card — 85 × 54 mm (8 per sheet)",
		Page: "A4", LargeurMM: 85.0, HauteurMM: 54.0, Colonnes: 2, Lignes: 4,
		MargeGaucheMM: 20.0, MargeHautMM: 20.0, PasHorizontalMM: 90.0, PasVerticalMM: 65.0,
	}
	return out
}

// ElementLabel is an element positioned in the label (coordinates in mm,
// top-left origin).
type ElementLabel struct {
	Kind     string  `json:"kind"`
	Field    string  `json:"field"` // key of ChampsExport for "texte" and "qr"
	Text     string  `json:"text"`  // value for "statique"
	XMM      float64 `json:"x"`
	YMM      float64 `json:"y"`
	WMM      float64 `json:"w"`
	HMM      float64 `json:"h"`
	Font     string  `json:"font"`
	SizePT   float64 `json:"size"`
	ColorHex string  `json:"color"`
	Align    string  `json:"align"`
}

// ElementLabelDefaut returns a default text element (like Python).
func ElementLabelDefaut() ElementLabel {
	return ElementLabel{
		Kind: "texte", Field: "nom_complet",
		XMM: 3.0, YMM: 3.0, WMM: 40.0, HMM: 9.0,
		Font: "Helvetica-Bold", SizePT: 11.0, ColorHex: "#1B4F91", Align: "centre",
	}
}

// Name returns the short label used in the messages and the UI.
func (e ElementLabel) Name() string {
	switch e.Kind {
	case "statique":
		if t := strings.TrimSpace(e.Text); t != "" {
			return t
		}
		return "fixed text"
	case "photo":
		return "photo"
	case "qr":
		return "QR " + e.Field
	default:
		return e.Field
	}
}

// Value returns the value displayed for this account (empty if missing).
func (e ElementLabel) Value(user map[string]any) string {
	if e.Kind == "statique" {
		return e.Text
	}
	return valeurChaine(user[e.Field])
}

// Validate checks the element; labelSize (optional) checks the overflow.
func (e ElementLabel) Validate(labelSize *[2]float64) []string {
	var erreurs []string
	if _, ok := TypesElement[e.Kind]; !ok {
		erreurs = append(erreurs, fmt.Sprintf("Element \"%s\": unknown type \"%s\".", premierNonVide(e.Field, e.Text), e.Kind))
	}
	if e.Kind == "texte" || e.Kind == "qr" {
		if _, ok := ChampsExport[e.Field]; !ok {
			erreurs = append(erreurs, fmt.Sprintf("Element \"%s\": unknown field (%s).", e.Field, clesTriees(ChampsExport)))
		}
	}
	if e.Kind == "statique" && strings.TrimSpace(e.Text) == "" {
		erreurs = append(erreurs, "Empty fixed text.")
	}
	if (e.Kind == "texte" || e.Kind == "statique") && !contientChaine(Polices, e.Font) {
		erreurs = append(erreurs, fmt.Sprintf("Unknown font \"%s\".", e.Font))
	}
	if _, ok := Alignements[e.Align]; !ok {
		erreurs = append(erreurs, fmt.Sprintf("Invalid alignment \"%s\" (gauche/centre/droite).", e.Align))
	}
	if !reCouleur.MatchString(e.ColorHex) {
		erreurs = append(erreurs, fmt.Sprintf("Invalid colour \"%s\" (format #RRGGBB).", e.ColorHex))
	}
	if e.SizePT <= 0 {
		erreurs = append(erreurs, "Positive font size required.")
	}
	if e.WMM <= 0 || e.HMM <= 0 {
		erreurs = append(erreurs, "Strictly positive width and height required.")
	}
	if e.XMM < -EpsMM || e.YMM < -EpsMM {
		erreurs = append(erreurs, "Negative position outside the label.")
	}
	if labelSize != nil {
		if e.XMM+e.WMM > labelSize[0]+EpsMM {
			erreurs = append(erreurs, fmt.Sprintf("Element \"%s\": overflows to the right of the label.", e.Name()))
		}
		if e.YMM+e.HMM > labelSize[1]+EpsMM {
			erreurs = append(erreurs, fmt.Sprintf("Element \"%s\": overflows at the bottom of the label.", e.Name()))
		}
	}
	return erreurs
}

// ToDict serializes the element to the Python format (roundings included).
func (e ElementLabel) ToDict() map[string]any {
	return map[string]any{
		"kind":  e.Kind,
		"field": e.Field,
		"text":  e.Text,
		"x":     arrondi(e.XMM, 2),
		"y":     arrondi(e.YMM, 2),
		"w":     arrondi(e.WMM, 2),
		"h":     arrondi(e.HMM, 2),
		"font":  e.Font,
		"size":  arrondi(e.SizePT, 1),
		"color": e.ColorHex,
		"align": e.Align,
	}
}

// ElementDepuisDict rebuilds an element from the Python format.
func ElementDepuisDict(data map[string]any) ElementLabel {
	return ElementLabel{
		Kind:     chaineDefaut(data["kind"], "texte"),
		Field:    chaineDefaut(data["field"], "nom_complet"),
		Text:     chaineDefaut(data["text"], ""),
		XMM:      nombreDefaut(data["x"], 3.0),
		YMM:      nombreDefaut(data["y"], 3.0),
		WMM:      nombreDefaut(data["w"], 40.0),
		HMM:      nombreDefaut(data["h"], 9.0),
		Font:     chaineDefaut(data["font"], "Helvetica-Bold"),
		SizePT:   nombreDefaut(data["size"], 11.0),
		ColorHex: chaineDefaut(data["color"], "#1B4F91"),
		Align:    chaineDefaut(data["align"], "centre"),
	}
}

// ModeleLabel is a label template: sheet + decoration + elements.
type ModeleLabel struct {
	ID         string         `json:"id"`
	Nom        string         `json:"name"`
	Planche    string         `json:"sheet"`
	FondHex    string         `json:"background"`
	BordureHex string         `json:"border"`
	Integre    bool           `json:"builtin"`
	Elements   []ElementLabel `json:"elements"`
}

// Spec returns the sheet of the template (nil if unknown).
func (m ModeleLabel) Spec() *Planche { return Planches[m.Planche] }

// Validate checks the template (messages in French, like Python).
func (m ModeleLabel) Validate() []string {
	var erreurs []string
	if !reID.MatchString(m.ID) {
		erreurs = append(erreurs, fmt.Sprintf("Invalid identifier \"%s\" (lower-case letters, digits, \"-\" and \"_\").", m.ID))
	}
	if strings.TrimSpace(m.Nom) == "" {
		erreurs = append(erreurs, "Empty template name.")
	}
	spec := m.Spec()
	if spec == nil {
		erreurs = append(erreurs, fmt.Sprintf("Unknown sheet \"%s\".", m.Planche))
		return erreurs
	}
	erreurs = append(erreurs, spec.Validate()...)
	for _, kv := range []struct{ nom, valeur string }{{"background", m.FondHex}, {"border", m.BordureHex}} {
		if kv.valeur != "" && !reCouleur.MatchString(kv.valeur) {
			erreurs = append(erreurs, fmt.Sprintf("Invalid %s colour \"%s\" (format #RRGGBB).", kv.nom, kv.valeur))
		}
	}
	if len(m.Elements) == 0 {
		erreurs = append(erreurs, "No element: the template must contain at least one field.")
	}
	taille := [2]float64{}
	taille[0], taille[1] = spec.LabelSizeMM()
	for _, el := range m.Elements {
		erreurs = append(erreurs, el.Validate(&taille)...)
	}
	return erreurs
}

// Clone returns a deep copy that is not marked as built-in.
func (m ModeleLabel) Clone() ModeleLabel {
	elements := make([]ElementLabel, len(m.Elements))
	copy(elements, m.Elements)
	m.Elements = elements
	m.Integre = false
	return m
}

// ElementIndexAt returns the last element containing the point (hit-test).
func (m ModeleLabel) ElementIndexAt(xMM, yMM float64) (int, bool) {
	trouve := -1
	for i, el := range m.Elements {
		if el.XMM <= xMM && xMM <= el.XMM+el.WMM && el.YMM <= yMM && yMM <= el.YMM+el.HMM {
			trouve = i
		}
	}
	return trouve, trouve >= 0
}

// ToDict serializes the template to the Python format.
func (m ModeleLabel) ToDict() map[string]any {
	elements := make([]map[string]any, 0, len(m.Elements))
	for _, el := range m.Elements {
		elements = append(elements, el.ToDict())
	}
	return map[string]any{
		"id":         m.ID,
		"name":       m.Nom,
		"sheet":      m.Planche,
		"background": m.FondHex,
		"border":     m.BordureHex,
		"builtin":    m.Integre,
		"elements":   elements,
	}
}

// ModeleDepuisDict rebuilds a template from the Python format.
func ModeleDepuisDict(data map[string]any) ModeleLabel {
	modele := ModeleLabel{
		ID:         chaineDefaut(data["id"], ""),
		Nom:        chaineDefaut(data["name"], ""),
		Planche:    chaineDefaut(data["sheet"], "avery_l7160"),
		FondHex:    chaineDefaut(data["background"], "#FFFFFF"),
		BordureHex: chaineDefaut(data["border"], ""),
		Integre:    booleenDefaut(data["builtin"], false),
	}
	if brut, ok := data["elements"]; ok {
		for _, item := range listeCartes(brut) {
			modele.Elements = append(modele.Elements, ElementDepuisDict(item))
		}
	}
	return modele
}

// listeCartes normalizes a list of JSON elements (from encoding/json or
// built in memory by ToDict).
func listeCartes(v any) []map[string]any {
	switch t := v.(type) {
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, item := range t {
			if carte, ok := item.(map[string]any); ok {
				out = append(out, carte)
			}
		}
		return out
	case []map[string]any:
		return t
	default:
		return nil
	}
}

// ModelesIntegres returns the 4 templates shipped with the application (all valid).
func ModelesIntegres() []ModeleLabel {
	bleu := ThemesCouleur[ThemeParDefaut]
	vert := ThemesCouleur["vert"]
	return []ModeleLabel{
		{
			ID: "etiquette_classe", Nom: "Class label — Avery L7160",
			Planche: "avery_l7160", FondHex: bleu.FondHex, BordureHex: bleu.TexteHex, Integre: true,
			Elements: []ElementLabel{
				{Kind: "texte", Field: "nom_complet", XMM: 3, YMM: 5, WMM: 44, HMM: 9, Font: "Helvetica-Bold", SizePT: 11, ColorHex: bleu.TexteHex, Align: "centre"},
				{Kind: "texte", Field: "identifiant", XMM: 3, YMM: 16, WMM: 44, HMM: 7, Font: "Helvetica", SizePT: 9, ColorHex: bleu.TexteHex, Align: "centre"},
				{Kind: "texte", Field: "classe", XMM: 3, YMM: 25, WMM: 44, HMM: 7, Font: "Helvetica", SizePT: 8, ColorHex: "#4A6FA5", Align: "centre"},
				{Kind: "qr", Field: "identifiant", XMM: 49, YMM: 12, WMM: 12, HMM: 12, Font: "Helvetica-Bold", SizePT: 11, ColorHex: bleu.TexteHex, Align: "centre"},
			},
		},
		{
			ID: "etiquette_large_photo", Nom: "Wide label + photo — Avery L7163",
			Planche: "avery_l7163", FondHex: vert.FondHex, BordureHex: vert.TexteHex, Integre: true,
			Elements: []ElementLabel{
				{Kind: "photo", Field: "", XMM: 4, YMM: 5, WMM: 20, HMM: 26, Font: "Helvetica-Bold", SizePT: 11, ColorHex: "#1B4F91", Align: "centre"},
				{Kind: "texte", Field: "nom_complet", XMM: 27, YMM: 8, WMM: 45, HMM: 10, Font: "Helvetica-Bold", SizePT: 13, ColorHex: vert.TexteHex, Align: "gauche"},
				{Kind: "texte", Field: "identifiant", XMM: 27, YMM: 19, WMM: 45, HMM: 7, Font: "Helvetica", SizePT: 9, ColorHex: vert.TexteHex, Align: "gauche"},
				{Kind: "texte", Field: "classe", XMM: 27, YMM: 27, WMM: 45, HMM: 7, Font: "Helvetica", SizePT: 8, ColorHex: "#4A6FA5", Align: "gauche"},
				{Kind: "qr", Field: "identifiant", XMM: 76, YMM: 11, WMM: 14, HMM: 14, Font: "Helvetica-Bold", SizePT: 11, ColorHex: vert.TexteHex, Align: "centre"},
			},
		},
		{
			ID: "badge_porteur", Nom: "Badge holder badge — 85 × 55 mm",
			Planche: "badge_85x55", FondHex: "#FFFFFF", BordureHex: "#1B4F91", Integre: true,
			Elements: []ElementLabel{
				{Kind: "statique", Text: "SCHOOL", XMM: 38, YMM: 3, WMM: 42, HMM: 6, Font: "Helvetica-Bold", SizePT: 8, ColorHex: "#4A6FA5", Align: "gauche"},
				{Kind: "photo", XMM: 5, YMM: 8, WMM: 30, HMM: 40, Font: "Helvetica-Bold", SizePT: 11, ColorHex: "#1B4F91", Align: "centre"},
				{Kind: "texte", Field: "nom_complet", XMM: 38, YMM: 12, WMM: 42, HMM: 10, Font: "Helvetica-Bold", SizePT: 12, ColorHex: "#1B4F91", Align: "gauche"},
				{Kind: "texte", Field: "classe", XMM: 38, YMM: 24, WMM: 42, HMM: 8, Font: "Helvetica", SizePT: 10, ColorHex: "#333333", Align: "gauche"},
				{Kind: "texte", Field: "identifiant", XMM: 38, YMM: 34, WMM: 42, HMM: 7, Font: "Helvetica", SizePT: 9, ColorHex: "#333333", Align: "gauche"},
				{Kind: "qr", Field: "identifiant", XMM: 38, YMM: 41, WMM: 12, HMM: 12, Font: "Helvetica-Bold", SizePT: 11, ColorHex: "#1B4F91", Align: "centre"},
			},
		},
		{
			ID: "carte_visite", Nom: "Business card — 85 × 54 mm",
			Planche: "carte_85x54", FondHex: "#FFFFFF", BordureHex: "#ECECEC", Integre: true,
			Elements: []ElementLabel{
				{Kind: "statique", Text: "NAME OF THE SCHOOL", XMM: 5, YMM: 4, WMM: 60, HMM: 7, Font: "Times-Bold", SizePT: 9, ColorHex: "#1B4F91", Align: "gauche"},
				{Kind: "texte", Field: "nom_complet", XMM: 5, YMM: 13, WMM: 60, HMM: 9, Font: "Helvetica-Bold", SizePT: 12, ColorHex: "#333333", Align: "gauche"},
				{Kind: "texte", Field: "identifiant", XMM: 5, YMM: 24, WMM: 55, HMM: 6, Font: "Helvetica", SizePT: 8.5, ColorHex: "#333333", Align: "gauche"},
				{Kind: "texte", Field: "mail", XMM: 5, YMM: 32, WMM: 55, HMM: 6, Font: "Helvetica", SizePT: 8.5, ColorHex: "#333333", Align: "gauche"},
				{Kind: "texte", Field: "classe", XMM: 5, YMM: 40, WMM: 55, HMM: 6, Font: "Helvetica", SizePT: 8, ColorHex: "#4A6FA5", Align: "gauche"},
				{Kind: "qr", Field: "identifiant", XMM: 65, YMM: 18, WMM: 15, HMM: 15, Font: "Helvetica-Bold", SizePT: 11, ColorHex: "#1B4F91", Align: "centre"},
			},
		},
	}
}

// ModelePourChamps builds a plain model (white, no border) with one line per
// field, on Avery L7160 or on the larger L7163, and an optional QR code.
func ModelePourChamps(large bool, champs []string, avecQR bool) ModeleLabel {
	const marge, qrMM = 3.0, 20.0
	modele := ModeleLabel{ID: "export", Nom: "Export", Planche: "avery_l7160", FondHex: "#FFFFFF"}
	if large {
		modele.Planche = "avery_l7163"
	}
	if len(champs) == 0 {
		champs = []string{"nom_complet", "identifiant"}
	}
	w, h := modele.Spec().LabelSizeMM()
	texteW := w - 2*marge
	if avecQR {
		texteW -= qrMM + marge
		modele.Elements = append(modele.Elements, ElementLabel{
			Kind: "qr", Field: "identifiant", XMM: w - marge - qrMM, YMM: (h - qrMM) / 2, WMM: qrMM, HMM: qrMM,
			Font: "Helvetica", SizePT: 9, ColorHex: "#000000", Align: "centre",
		})
	}
	const ligneMM = 7.0
	y := (h - ligneMM*float64(len(champs))) / 2
	for i, champ := range champs {
		el := ElementLabel{
			Kind: "texte", Field: champ, XMM: marge, YMM: y + float64(i)*ligneMM, WMM: texteW, HMM: ligneMM,
			Font: "Helvetica", SizePT: 9, ColorHex: "#000000", Align: "gauche",
		}
		if i == 0 {
			el.Font, el.SizePT = "Helvetica-Bold", 12
		}
		modele.Elements = append(modele.Elements, el)
	}
	return modele
}

// CheminModelesParDefaut returns the default path of the templates.
func CheminModelesParDefaut() string {
	dir, err := config.ConfigDir()
	if err != nil || dir == "" {
		return NomFichier
	}
	return filepath.Join(dir, NomFichier)
}

// ChargerModeles returns the built-in templates + the custom ones saved
// (missing or unreadable file → built-in ones only).
func ChargerModeles(chemin string) []ModeleLabel {
	if chemin == "" {
		chemin = CheminModelesParDefaut()
	}
	data, err := os.ReadFile(chemin)
	if err != nil {
		return ModelesIntegres()
	}
	var brut any
	if err := json.Unmarshal(data, &brut); err != nil {
		return ModelesIntegres()
	}
	var items []any
	switch v := brut.(type) {
	case []any:
		items = v
	case map[string]any:
		liste, ok := v["modeles"].([]any)
		if !ok {
			return ModelesIntegres()
		}
		items = liste
	default:
		return ModelesIntegres()
	}
	var modeles []ModeleLabel
	for _, item := range items {
		carte, ok := item.(map[string]any)
		if !ok {
			continue
		}
		modele := ModeleDepuisDict(carte)
		if strings.TrimSpace(modele.ID) != "" && strings.TrimSpace(modele.Nom) != "" {
			modeles = append(modeles, modele)
		}
	}
	return modeles
}

// SauvegarderModeles writes the templates in the Python format ({"modeles": [...]} object).
func SauvegarderModeles(modeles []ModeleLabel, chemin string) (string, error) {
	if chemin == "" {
		chemin = CheminModelesParDefaut()
	}
	if dir := filepath.Dir(chemin); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("label: creating the folder %s: %w", dir, err)
		}
	}
	dicts := make([]map[string]any, 0, len(modeles))
	for _, m := range modeles {
		dicts = append(dicts, m.ToDict())
	}
	data, err := json.MarshalIndent(map[string]any{"modeles": dicts}, "", "  ")
	if err != nil {
		return "", fmt.Errorf("label: JSON encoding: %w", err)
	}
	if err := os.WriteFile(chemin, data, 0o644); err != nil {
		return "", fmt.Errorf("label: writing %s: %w", chemin, err)
	}
	return chemin, nil
}

// IDModeleUnique returns a free identifier for a duplication
// (base, base-2, base-3…), with accents folded and case ignored.
func IDModeleUnique(modeles []ModeleLabel, base string) string {
	plie := plierAccents(strings.ToLower(strings.TrimSpace(base)))
	nettoye := strings.Trim(reNonID.ReplaceAllString(plie, "-"), "-")
	if nettoye == "" || !reID.MatchString(nettoye) {
		nettoye = "modele"
	}
	pris := make(map[string]bool, len(modeles))
	for _, m := range modeles {
		pris[m.ID] = true
	}
	candidat := nettoye
	for i := 2; pris[candidat]; i++ {
		candidat = fmt.Sprintf("%s-%d", nettoye, i)
	}
	return candidat
}

// DupliquerModele makes a deep copy of a template with a new id/name.
func DupliquerModele(modeles []ModeleLabel, modele ModeleLabel, nouveauNom string) ModeleLabel {
	clone := modele.Clone()
	clone.ID = IDModeleUnique(modeles, modele.ID)
	if nom := strings.TrimSpace(nouveauNom); nom != "" {
		clone.Nom = nom
	} else {
		clone.Nom = modele.Nom + " (copy)"
	}
	return clone
}

// ExporterModele writes a single template as JSON.
func ExporterModele(modele ModeleLabel, dest string) (string, error) {
	if dir := filepath.Dir(dest); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("label: creating the folder %s: %w", dir, err)
		}
	}
	data, err := json.MarshalIndent(modele.ToDict(), "", "  ")
	if err != nil {
		return "", fmt.Errorf("label: JSON encoding: %w", err)
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("label: writing %s: %w", dest, err)
	}
	return dest, nil
}

// ImporterModele reads a JSON template (fails if invalid).
func ImporterModele(chemin string) (ModeleLabel, error) {
	data, err := os.ReadFile(chemin)
	if err != nil {
		return ModeleLabel{}, fmt.Errorf("label: cannot read the template: %w", err)
	}
	var brut any
	if err := json.Unmarshal(data, &brut); err != nil {
		return ModeleLabel{}, fmt.Errorf("label: cannot read the template: %w", err)
	}
	carte, ok := brut.(map[string]any)
	if !ok {
		return ModeleLabel{}, fmt.Errorf("label: invalid template format (JSON object expected)")
	}
	modele := ModeleDepuisDict(carte)
	if errs := modele.Validate(); len(errs) > 0 {
		return ModeleLabel{}, fmt.Errorf("label: invalid template: %s", strings.Join(errs, "; "))
	}
	return modele, nil
}

// ─── PDF rendering ───────────────────────────────────────────────────────

// RendreEtiquettesPDF generates the PDF label sheet for users and
// returns the bytes of the PDF and the number of pages.
//
// photos is indexed by identifier (sAMAccountName, lowercase): AD photo
// (jpegPhoto/thumbnailPhoto) or file processed by M12. A user may
// also carry a "photo" key ([]byte) in their row.
func RendreEtiquettesPDF(users []map[string]any, modele ModeleLabel, photos map[string][]byte) ([]byte, int, error) {
	if errs := modele.Validate(); len(errs) > 0 {
		return nil, 0, fmt.Errorf("label: invalid label template: %s", strings.Join(errs, "; "))
	}
	planche := modele.Spec()
	parPlanche := planche.ParPlanche()

	pdf := gofpdf.New("P", "mm", planche.Page, "")
	pdf.SetMargins(0, 0, 0)
	pdf.SetAutoPageBreak(false, 0)

	compteur := 0
	pages := 0
	if len(users) == 0 {
		pdf.AddPage()
	}
	for index, user := range users {
		pos := index % parPlanche
		if pos == 0 {
			pdf.AddPage()
			if index > 0 {
				pages++
			}
		}
		lx, ly := planche.OriginLabel(pos/planche.Colonnes, pos%planche.Colonnes)
		dessinerDecor(pdf, modele.FondHex, modele.BordureHex, lx, ly, planche.LargeurMM, planche.HauteurMM)

		for _, el := range modele.Elements {
			valeur := el.Value(user)
			ex, ey := lx+el.XMM, ly+el.YMM
			switch el.Kind {
			case "photo":
				photo := photoPour(user, photos)
				dessinerPhoto(pdf, photo, ex, ey, el.WMM, el.HMM, "#E4E4E4", &compteur)
			case "qr":
				if valeur == "" {
					continue
				}
				dessinerQR(pdf, valeur, ex, ey, math.Min(el.WMM, el.HMM), el.ColorHex, &compteur)
			default:
				if valeur != "" {
					dessinerTexte(pdf, valeur, ex, ey, el.WMM, el.HMM, el.SizePT, el.Font, el.ColorHex, el.Align)
				}
			}
		}
	}
	pages++

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, 0, fmt.Errorf("label: generating the PDF: %w", err)
	}
	if err := pdf.Error(); err != nil {
		return nil, 0, fmt.Errorf("label: generating the PDF: %w", err)
	}
	return out.Bytes(), pages, nil
}

// OptionsTrombinoscope groups the layout settings of a
// photo directory.
type OptionsTrombinoscope struct {
	Page      string // "A4" (default) or "A3"
	Colonnes  int    // 0 = 4 (default), bounded to [1, 8]
	Titre     string
	SousTitre string
	Photos    map[string][]byte
	AccentHex string // empty = default theme
}

// ColonnesParDefaut is the default number of columns of the photo directory.
const ColonnesParDefaut = 4

// GenererTrombinoscopePDF generates a photo + name grid on A4 or A3 and
// returns the bytes of the PDF and the number of pages.
func GenererTrombinoscopePDF(entries []map[string]any, opts OptionsTrombinoscope) ([]byte, int, error) {
	page := opts.Page
	if page == "" {
		page = "A4"
	}
	if _, ok := TaillePagesMM[page]; !ok {
		return nil, 0, fmt.Errorf("label: unknown page format \"%s\" (A4 or A3)", page)
	}
	colonnes := opts.Colonnes
	if colonnes == 0 {
		colonnes = ColonnesParDefaut
	}
	colonnes = max(1, min(colonnes, 8))
	if len(entries) == 0 {
		return nil, 0, fmt.Errorf("label: no account to lay out")
	}

	accent := opts.AccentHex
	if accent == "" {
		accent = ThemesCouleur[ThemeParDefaut].TexteHex
	}
	photos := opts.Photos
	if photos == nil {
		photos = map[string][]byte{}
	}

	pageW, pageH := TaillePagesMM[page][0], TaillePagesMM[page][1]
	const (
		margeMM = 12.0
		gapMM   = 6.0
	)
	cellW := (pageW - 2*margeMM - float64(colonnes-1)*gapMM) / float64(colonnes)
	photoW := cellW - 6.0
	photoH := photoW * 4 / 3
	const (
		nomHMM    = 7.0
		classeHMM = 5.5
		padMM     = 3.0
	)
	cellH := padMM*2 + photoH + nomHMM + classeHMM

	var headerH float64
	switch {
	case opts.Titre != "" && opts.SousTitre != "":
		headerH = 16.0
	case opts.Titre != "" || opts.SousTitre != "":
		headerH = 10.0
	default:
		headerH = 4.0
	}
	rows := int(math.Floor((pageH - 2*margeMM - headerH) / (cellH + gapMM)))
	if rows < 1 {
		return nil, 0, fmt.Errorf("label: photo directory: the page is too small for this layout")
	}

	pdf := gofpdf.New("P", "mm", page, "")
	pdf.SetMargins(0, 0, 0)
	pdf.SetAutoPageBreak(false, 0)

	parPage := rows * colonnes
	compteur := 0
	pages := 0
	for index, entry := range entries {
		pos := index % parPage
		if pos == 0 {
			pdf.AddPage()
			if index > 0 {
				pages++
			}
			dessinerEnteteTrombi(pdf, opts.Titre, opts.SousTitre, pageW, margeMM, headerH, accent)
		}
		row, col := pos/colonnes, pos%colonnes
		xMM := margeMM + float64(col)*(cellW+gapMM)
		yTopMM := margeMM + headerH + float64(row)*(cellH+gapMM)
		dessinerCelluleTrombi(pdf, entry, xMM, yTopMM, cellW, cellH, photoW, photoH, padMM, nomHMM, classeHMM, photos, accent, &compteur)
	}
	pages++

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, 0, fmt.Errorf("label: generating the PDF: %w", err)
	}
	if err := pdf.Error(); err != nil {
		return nil, 0, fmt.Errorf("label: generating the PDF: %w", err)
	}
	return out.Bytes(), pages, nil
}

// Initiales returns the initials of a full name.
func Initiales(libelle string) string {
	champs := strings.Fields(strings.TrimSpace(libelle))
	var alpha []string
	for _, champ := range champs {
		for _, r := range champ {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= 0xC0 && r <= 0x24F) {
				alpha = append(alpha, champ)
				break
			}
		}
	}
	var b strings.Builder
	for i, champ := range alpha {
		if i >= 2 {
			break
		}
		for _, r := range champ {
			b.WriteRune(r)
			break
		}
	}
	initiales := strings.ToUpper(b.String())
	if len([]rune(initiales)) >= 2 {
		return initiales
	}
	// Fallback: first two alphanumeric characters of the label.
	var nettoies []rune
	for _, r := range strings.TrimSpace(libelle) {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= 0xC0 && r <= 0x24F) {
			nettoies = append(nettoies, r)
		}
	}
	texte := strings.ToUpper(string(nettoies))
	if r := []rune(texte); len(r) > 0 {
		if len(r) > 2 {
			r = r[:2]
		}
		return string(r)
	}
	return "?"
}

// BuildLigneExport builds an export row from the raw user
// attributes (dn, sam, cn, givenName, sn, mail, disabled…).
func BuildLigneExport(attrs map[string]any) map[string]any {
	dn := valeurChaine(attrs["dn"])
	classe := ""
	if _, parent := config.CutDN(dn); parent != "" {
		classe = config.DNName(parent)
	}
	identifiant := valeurChaine(attrs["sam"])
	if identifiant == "" {
		identifiant = valeurChaine(attrs["sAMAccountName"])
	}
	etat := "Active"
	if booleenDefaut(attrs["disabled"], false) {
		etat = "Disabled"
	}
	return map[string]any{
		"identifiant":  identifiant,
		"nom_complet":  valeurChaine(attrs["cn"]),
		"prenom":       valeurChaine(attrs["givenName"]),
		"nom":          valeurChaine(attrs["sn"]),
		"classe":       classe,
		"mail":         valeurChaine(attrs["mail"]),
		"etat":         etat,
		"mot_de_passe": "",
	}
}

// ─── Low-level drawing (gofpdf) ─────────────────────────────────────────

func dessinerDecor(pdf *gofpdf.Fpdf, fondHex, bordureHex string, x, y, w, h float64) {
	if c, ok := hexVersRGB(fondHex); ok {
		pdf.SetFillColor(c[0], c[1], c[2])
	} else {
		pdf.SetFillColor(255, 255, 255)
	}
	pdf.Rect(x, y, w, h, "F")
	if bordureHex != "" {
		if c, ok := hexVersRGB(bordureHex); ok {
			pdf.SetDrawColor(c[0], c[1], c[2])
			pdf.SetLineWidth(0.6)
			pdf.Rect(x+0.5, y+0.5, w-1, h-1, "D")
		}
	}
}

// policeGofpdf translates a reportlab font into a gofpdf (family, style) pair.
func policeGofpdf(police string) (string, string) {
	switch police {
	case "Helvetica-Bold":
		return "Helvetica", "B"
	case "Helvetica-Oblique":
		return "Helvetica", "I"
	case "Times-Roman":
		return "Times", ""
	case "Times-Bold":
		return "Times", "B"
	case "Courier":
		return "Courier", ""
	default:
		return "Helvetica", ""
	}
}

func appliquerPolice(pdf *gofpdf.Fpdf, police string, taille float64) {
	famille, style := policeGofpdf(police)
	pdf.SetFont(famille, style, taille)
}

// dessinerTexte writes a text on one line, vertically centred in the
// box, shrunk then truncated to fit the width.
func dessinerTexte(pdf *gofpdf.Fpdf, texte string, x, yTop, w, h, taillePT float64, police, couleurHex, align string) {
	const mmParPoint = 25.4 / 72
	texte = encoderCP1252(texte)
	taille := taillePT
	appliquerPolice(pdf, police, taille)
	for taille > PoliceMinPT && pdf.GetStringWidth(texte) > w {
		taille -= 0.5
		appliquerPolice(pdf, police, taille)
	}
	if pdf.GetStringWidth(texte) > w {
		suite := encoderCP1252("…")
		for len(texte) > 0 && pdf.GetStringWidth(texte+suite) > w {
			texte = texte[:len(texte)-1] // one byte = one character in cp1252
		}
		if texte != "" {
			texte += suite
		}
	}
	baseline := yTop + h/2 + taille*0.36*mmParPoint
	if c, ok := hexVersRGB(couleurHex); ok {
		pdf.SetTextColor(c[0], c[1], c[2])
	}
	largeur := pdf.GetStringWidth(texte)
	switch align {
	case "gauche":
		pdf.Text(x, baseline, texte)
	case "droite":
		pdf.Text(x+w-largeur, baseline, texte)
	default:
		pdf.Text(x+(w-largeur)/2, baseline, texte)
	}
}

// cp1252Extra holds the characters that cp1252 stores between 0x80 and 0x9F.
var cp1252Extra = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87,
	'ˆ': 0x88, '‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E,
	'‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// encoderCP1252 converts text to the encoding of the PDF core fonts. A letter
// missing from it loses its accent ("ć" → "c"); anything else becomes "?".
func encoderCP1252(texte string) string {
	out := make([]byte, 0, len(texte))
	for _, r := range texte {
		if r < 0x80 || (r >= 0xA0 && r <= 0xFF) {
			out = append(out, byte(r))
			continue
		}
		if b, ok := cp1252Extra[r]; ok {
			out = append(out, b)
			continue
		}
		minuscule := unicode.ToLower(r)
		base, ok := tableAccents[minuscule]
		switch {
		case !ok:
			base = "?"
		case minuscule != r:
			base = strings.ToUpper(base)
		}
		out = append(out, base...)
	}
	return string(out)
}

func dessinerQR(pdf *gofpdf.Fpdf, valeur string, x, y, tailleMM float64, couleurHex string, compteur *int) {
	code, err := qr.Encode(valeur, qr.M, qr.Auto)
	if err != nil {
		return
	}
	const pixels = 256
	code, err = barcode.Scale(code, pixels, pixels)
	if err != nil {
		return
	}
	img := image.Image(code)
	if c, ok := hexVersRGBA(couleurHex); ok {
		img = coloriser(img, c)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return
	}
	nom := fmt.Sprintf("qr-%d", *compteur)
	*compteur++
	pdf.RegisterImageOptionsReader(nom, gofpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(buf.Bytes()))
	pdf.ImageOptions(nom, x, y, tailleMM, tailleMM, false, gofpdf.ImageOptions{ImageType: "PNG"}, 0, "")
}

func dessinerPhoto(pdf *gofpdf.Fpdf, donnees []byte, x, y, w, h float64, placeholderHex string, compteur *int) bool {
	if len(donnees) > 0 {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(donnees))
		if err == nil && cfg.Width > 0 && cfg.Height > 0 {
			var it string
			switch format {
			case "jpeg":
				it = "JPG"
			case "png":
				if donnees = pngSimple(donnees); donnees != nil {
					it = "PNG"
				}
			}
			if it != "" {
				ech := math.Min(w/float64(cfg.Width), h/float64(cfg.Height))
				dw, dh := float64(cfg.Width)*ech, float64(cfg.Height)*ech
				nom := fmt.Sprintf("photo-%d", *compteur)
				*compteur++
				pdf.RegisterImageOptionsReader(nom, gofpdf.ImageOptions{ImageType: it}, bytes.NewReader(donnees))
				pdf.ImageOptions(nom, x+(w-dw)/2, y+(h-dh)/2, dw, dh, false, gofpdf.ImageOptions{ImageType: it}, 0, "")
				return true
			}
		}
	}
	if c, ok := hexVersRGB(placeholderHex); ok {
		pdf.SetFillColor(c[0], c[1], c[2])
	} else {
		pdf.SetFillColor(228, 228, 228)
	}
	pdf.RoundedRect(x, y, w, h, 3, "1234", "F")
	return false
}

// pngSimple re-encodes a PNG as 8-bit, non-interlaced: gofpdf refuses the
// others and then fails the whole document. It returns nil if unreadable.
func pngSimple(donnees []byte) []byte {
	src, err := png.Decode(bytes.NewReader(donnees))
	if err != nil {
		return nil
	}
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil
	}
	return buf.Bytes()
}

// photoPour looks for the photo of a user: first in the table indexed by
// identifier (lowercase), then in a possible "photo" key of the row.
func photoPour(user map[string]any, photos map[string][]byte) []byte {
	if photos != nil {
		if p := photos[strings.ToLower(valeurChaine(user["identifiant"]))]; len(p) > 0 {
			return p
		}
	}
	return octetsDe(user["photo"])
}

func dessinerEnteteTrombi(pdf *gofpdf.Fpdf, titre, sousTitre string, pageW, margeMM, headerH float64, accent string) {
	if titre == "" && sousTitre == "" {
		return
	}
	largeur := pageW - 2*margeMM
	curseur := 0.0
	if titre != "" {
		dessinerTexte(pdf, titre, margeMM, margeMM, largeur, 9, 16, "Helvetica-Bold", accent, "gauche")
		curseur = 9.0
	}
	if sousTitre != "" {
		dessinerTexte(pdf, sousTitre, margeMM, margeMM+curseur, largeur, 5, 9, "Helvetica", "#666666", "gauche")
	}
	if c, ok := hexVersRGB(accent); ok {
		pdf.SetDrawColor(c[0], c[1], c[2])
	}
	pdf.SetLineWidth(0.8)
	y := margeMM + headerH - 1
	pdf.Line(margeMM, y, pageW-margeMM, y)
}

func dessinerCelluleTrombi(pdf *gofpdf.Fpdf, entry map[string]any, x, yTop, cellW, cellH, photoW, photoH, pad, nomH, classeH float64, photos map[string][]byte, accent string, compteur *int) {
	pdf.SetFillColor(255, 255, 255)
	pdf.SetDrawColor(217, 217, 217)
	pdf.SetLineWidth(0.5)
	pdf.RoundedRect(x, yTop, cellW, cellH, 3, "1234", "FD")

	identifiant := valeurChaine(entry["identifiant"])
	photoX := x + (cellW-photoW)/2
	photoTop := yTop + pad
	photo := photos[strings.ToLower(identifiant)]
	if len(photo) == 0 {
		photo = octetsDe(entry["photo"])
	}
	dessine := dessinerPhoto(pdf, photo, photoX, photoTop, photoW, photoH, "#EFEFEF", compteur)
	if !dessine {
		nom := valeurChaine(entry["nom_complet"])
		if nom == "" {
			nom = identifiant
		}
		dessinerTexte(pdf, Initiales(nom), photoX, photoTop, photoW, photoH, 22, "Helvetica-Bold", "#9A9A9A", "centre")
	}

	texteTop := photoTop + photoH + 1
	nom := valeurChaine(entry["nom_complet"])
	if nom == "" {
		nom = valeurChaine(entry["cn"])
	}
	if nom == "" {
		nom = identifiant
	}
	dessinerTexte(pdf, nom, x+pad, texteTop, cellW-2*pad, nomH, 10, "Helvetica-Bold", "#333333", "centre")
	if classe := valeurChaine(entry["classe"]); classe != "" {
		dessinerTexte(pdf, classe, x+pad, texteTop+nomH, cellW-2*pad, classeH, 8.5, "Helvetica", accent, "centre")
	}
}

// coloriser replaces the dark modules of a QR code with a given colour.
func coloriser(img image.Image, c color.RGBA) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if (r+g+bl)/3 < 0x8000 {
				out.SetRGBA(x, y, c)
			} else {
				out.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	return out
}

// ─── Helpers ─────────────────────────────────────────────────────────────

func hexVersRGB(hex string) ([3]int, bool) {
	if !reCouleur.MatchString(hex) {
		return [3]int{}, false
	}
	var r, g, b int
	_, _ = fmt.Sscanf(hex[1:], "%02x%02x%02x", &r, &g, &b)
	return [3]int{r, g, b}, true
}

func hexVersRGBA(hex string) (color.RGBA, bool) {
	if !reCouleur.MatchString(hex) {
		return color.RGBA{}, false
	}
	var r, g, b int
	_, _ = fmt.Sscanf(hex[1:], "%02x%02x%02x", &r, &g, &b)
	return color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}, true
}

func valeurChaine(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return fmt.Sprint(t)
	}
}

func octetsDe(v any) []byte {
	switch t := v.(type) {
	case []byte:
		return t
	case string:
		return []byte(t)
	default:
		return nil
	}
}

func chaineDefaut(v any, defaut string) string {
	if v == nil {
		return defaut
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func nombreDefaut(v any, defaut float64) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f
		}
	}
	return defaut
}

func booleenDefaut(v any, defaut bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return defaut
}

func arrondi(v float64, decimales int) float64 {
	facteur := math.Pow(10, float64(decimales))
	return math.RoundToEven(v*facteur) / facteur
}

func contientChaine(liste []string, cible string) bool {
	for _, s := range liste {
		if s == cible {
			return true
		}
	}
	return false
}

func premierNonVide(valeurs ...string) string {
	for _, v := range valeurs {
		if v != "" {
			return v
		}
	}
	return ""
}

func clesTriees(m map[string]string) string {
	cles := make([]string, 0, len(m))
	for k := range m {
		cles = append(cles, k)
	}
	// Simple sort (the error labels are not compared word for word).
	for i := 1; i < len(cles); i++ {
		for j := i; j > 0 && cles[j-1] > cles[j]; j-- {
			cles[j-1], cles[j] = cles[j], cles[j-1]
		}
	}
	return strings.Join(cles, ", ")
}

// tableAccents ties the decomposable Latin letters to their base. Reproduces
// the result of NFKD + removal of the diacritics for Latin languages.
var tableAccents = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'ĉ': "c", 'ċ': "c", 'č': "c",
	'ď': "d", 'đ': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ĕ': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ĝ': "g", 'ğ': "g", 'ġ': "g", 'ģ': "g",
	'ĥ': "h", 'ħ': "h",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ĩ': "i", 'ī': "i", 'ĭ': "i", 'į': "i", 'ı': "i",
	'ĵ': "j",
	'ķ': "k",
	'ĺ': "l", 'ļ': "l", 'ľ': "l", 'ŀ': "l", 'ł': "l",
	'ñ': "n", 'ń': "n", 'ņ': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ŏ': "o", 'ő': "o",
	'ŕ': "r", 'ŗ': "r", 'ř': "r",
	'ś': "s", 'ŝ': "s", 'ş': "s", 'š': "s",
	'ţ': "t", 'ť': "t", 'ŧ': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ũ': "u", 'ū': "u", 'ŭ': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ŵ': "w",
	'ý': "y", 'ÿ': "y", 'ŷ': "y",
	'ź': "z", 'ż': "z", 'ž': "z",
}

// plierAccents replaces the accented letters with their base (the case must
// already be lowered before the call).
func plierAccents(texte string) string {
	var b strings.Builder
	for _, r := range texte {
		if base, ok := tableAccents[r]; ok {
			b.WriteString(base)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
