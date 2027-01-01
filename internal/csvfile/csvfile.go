// Package csvfile reads the CSV files imported by the user: accounts,
// migrations, passwords.
package csvfile

import (
	"bytes"
	"encoding/csv"
	"io"
	"strings"
	"unicode/utf8"
)

// cp1252High holds the characters of the bytes 0x80 to 0x9F in Windows-1252.
// The five unassigned bytes become U+FFFD.
var cp1252High = []rune("€\ufffd‚ƒ„…†‡ˆ‰Š‹Œ\ufffdŽ\ufffd\ufffd‘’“”•–—˜™š›œ\ufffdžŸ")

// Read returns the records of a CSV file. Excel writes either UTF-8 with a
// byte order mark or Windows-1252: both are accepted, like plain UTF-8. The
// separator (";" or ",") is the most frequent one in the header row.
func Read(r io.Reader) ([][]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	text := decode(data)

	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = ';'
	header, _, _ := strings.Cut(strings.TrimLeft(text, "\r\n"), "\n")
	if strings.Count(header, ",") > strings.Count(header, ";") {
		reader.Comma = ','
	}
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	return reader.ReadAll()
}

// decode converts the content of a file to a string without byte order mark.
func decode(data []byte) string {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if utf8.Valid(data) {
		return string(data)
	}
	var text strings.Builder
	for _, b := range data {
		switch {
		case b >= 0x80 && b <= 0x9F:
			text.WriteRune(cp1252High[b-0x80])
		default:
			text.WriteRune(rune(b))
		}
	}
	return text.String()
}

// aliases maps an accepted English name to the French column name, which
// existing files use.
var aliases = map[string]string{
	"first_name": "prenom",
	"firstname":  "prenom",
	"last_name":  "nom",
	"lastname":   "nom",
	"class":      "classe",
	"mail":       "email",
	"identifier": "identifiant",
	"username":   "identifiant",
	"source_ou":  "ou_source",
	"target_ou":  "ou_cible",
}

// Indexes returns the position of each column by French name. Case and outer
// spaces are ignored, and a space counts as "_" in an English name.
// A column given under its French name wins over its English alias.
func Indexes(header []string) map[string]int {
	indexes := make(map[string]int, len(header))
	translated := make(map[string]int)
	for i, name := range header {
		name = strings.ToLower(strings.TrimSpace(name))
		indexes[name] = i
		if french, ok := aliases[strings.ReplaceAll(name, " ", "_")]; ok {
			translated[french] = i
		}
	}
	for name, i := range translated {
		if _, ok := indexes[name]; !ok {
			indexes[name] = i
		}
	}
	return indexes
}
