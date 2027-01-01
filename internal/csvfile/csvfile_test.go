package csvfile

import (
	"reflect"
	"strings"
	"testing"
)

func TestIndexes(t *testing.T) {
	cases := []struct {
		name   string
		header []string
		want   map[string]int
	}{
		{"French", []string{"prenom", " Nom ", "ou", "classe", "email"}, map[string]int{"prenom": 0, "nom": 1, "ou": 2, "classe": 3, "email": 4}},
		{"English", []string{"first_name", "Last Name", "ou", "class", "email"}, map[string]int{"prenom": 0, "nom": 1, "ou": 2, "classe": 3, "email": 4}},
		{"English migration", []string{"identifier", "source_ou", "target_ou"}, map[string]int{"identifiant": 0, "ou_source": 1, "ou_cible": 2}},
		{"French wins", []string{"mail", "email"}, map[string]int{"email": 1}},
		{"other column", []string{"sAMAccountName"}, map[string]int{"samaccountname": 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Indexes(c.header)
			for column, i := range c.want {
				if g, ok := got[column]; !ok || g != i {
					t.Errorf("%s = %d (found: %v), expected %d", column, g, ok, i)
				}
			}
		})
	}
}

func TestRead(t *testing.T) {
	want := [][]string{{"prenom", "nom", "ou"}, {"Zoé", "Lefèvre", "OU=6e,DC=a,DC=b"}}
	cases := map[string]string{
		"UTF-8":                 "prenom;nom;ou\nZoé;Lefèvre;OU=6e,DC=a,DC=b\n",
		"UTF-8 with a mark":     "\ufeffprenom;nom;ou\r\nZoé;Lefèvre;OU=6e,DC=a,DC=b\r\n",
		"Windows-1252":          "prenom;nom;ou\r\nZo\xe9;Lef\xe8vre;OU=6e,DC=a,DC=b\r\n",
		"comma":                 "prenom,nom,ou\nZoé,Lefèvre,\"OU=6e,DC=a,DC=b\"\n",
		"mark and quoted names": "\ufeff\"prenom\";\"nom\";\"ou\"\nZoé;Lefèvre;OU=6e,DC=a,DC=b\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Read(strings.NewReader(content))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %q, expected %q", got, want)
			}
		})
	}
}

// A file with a single column of DNs must not be split on their commas.
func TestReadSingleColumn(t *testing.T) {
	got, err := Read(strings.NewReader("identifiant\nCN=Léa,OU=6e,DC=a\n"))
	if err != nil || len(got) != 2 || len(got[1]) != 1 {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestDecodeWindows1252(t *testing.T) {
	if len(cp1252High) != 32 {
		t.Fatalf("%d characters in the table, expected 32", len(cp1252High))
	}
	if got := decode([]byte("\x80 \x8cuvre l\x92\xe9t\xe9 \x9f")); got != "€ Œuvre l’été Ÿ" {
		t.Errorf("got %q", got)
	}
}
