package label

import (
	"bytes"
	"compress/zlib"
	"image"
	"image/png"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	streamRE = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
	textRE   = regexp.MustCompile(`(?s)BT ([\d.-]+) ([\d.-]+) Td \((.*?)\) Tj ET`)
)

// pdfTexts returns the height in points, from the bottom of the page, of every
// text drawn in the PDF. Keys are the raw cp1252 strings.
func pdfTexts(t *testing.T, data []byte) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for _, m := range streamRE.FindAllSubmatch(data, -1) {
		zr, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			continue
		}
		content, _ := io.ReadAll(zr)
		for _, txt := range textRE.FindAllSubmatch(content, -1) {
			y, _ := strconv.ParseFloat(string(txt[2]), 64)
			out[string(txt[3])] = y
		}
	}
	return out
}

func accentedRow() map[string]any {
	return BuildLigneExport(map[string]any{
		"dn": "CN=x,OU=3emeA,DC=lycee,DC=local", "sam": "zoe.lefevre", "cn": "Zoé Lefèvre",
		"givenName": "Zoé", "sn": "Lefèvre", "mail": "zoe@lycee.fr",
	})
}

func TestLabelsKeepAccents(t *testing.T) {
	data, _, err := RendreEtiquettesPDF([]map[string]any{accentedRow()}, ModelePourChamps(false, nil, false), nil)
	if err != nil {
		t.Fatal(err)
	}
	texts := pdfTexts(t, data)
	if _, ok := texts["Zo\xe9 Lef\xe8vre"]; !ok {
		t.Errorf("accented name not drawn in cp1252: %v", texts)
	}
}

func TestPhotoSheetTitleIsAtTheTop(t *testing.T) {
	data, _, err := GenererTrombinoscopePDF([]map[string]any{accentedRow()}, OptionsTrombinoscope{Titre: "Élèves"})
	if err != nil {
		t.Fatal(err)
	}
	texts := pdfTexts(t, data)
	if y := texts["\xc9l\xe8ves"]; y < 750 { // A4 is 842 pt high
		t.Errorf("title at %.0f pt from the bottom: %v", y, texts)
	}
}

func TestModelePourChampsIsAlwaysValid(t *testing.T) {
	all := []string{"nom_complet", "identifiant", "classe", "mail"}
	for mask := 0; mask < 1<<len(all); mask++ {
		var fields []string
		for i, f := range all {
			if mask&(1<<i) != 0 {
				fields = append(fields, f)
			}
		}
		for _, large := range []bool{false, true} {
			for _, qr := range []bool{false, true} {
				if errs := ModelePourChamps(large, fields, qr).Validate(); len(errs) > 0 {
					t.Errorf("large=%v qr=%v %v: %s", large, qr, fields, strings.Join(errs, "; "))
				}
			}
		}
	}
}

// gofpdf refuses 16-bit PNG files and then fails the whole document: one such
// photo in the directory must not prevent the export of the others.
func TestPhotoSheetAcceptsAnyPNG(t *testing.T) {
	var deep bytes.Buffer
	if err := png.Encode(&deep, image.NewNRGBA64(image.Rect(0, 0, 30, 40))); err != nil {
		t.Fatal(err)
	}
	truncated := deep.Bytes()[:deep.Len()-20]
	for name, photo := range map[string][]byte{"16-bit": deep.Bytes(), "truncated": truncated} {
		_, _, err := GenererTrombinoscopePDF([]map[string]any{accentedRow()},
			OptionsTrombinoscope{Photos: map[string][]byte{"zoe.lefevre": photo}})
		if err != nil {
			t.Errorf("%s PNG: %v", name, err)
		}
	}
}
