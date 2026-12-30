package ad

import (
	"errors"
	"testing"
)

// TestScriptParamsValidate checks which script names are accepted.
func TestScriptParamsValidate(t *testing.T) {
	const dn = "CN=Test,OU=Users,DC=X"
	cases := []struct {
		dn, script string
		want       error
	}{
		{"", "logon.bat", ErrUserDNManquant},
		{dn, "logon.bat", nil},
		{dn, "Logon.CMD", nil},
		{dn, `classes\6eA.vbs`, nil},
		{dn, "%USERNAME%.bat", nil},
		{dn, "", ErrScriptVide},
		{dn, ".bat", ErrScriptVide},
		{dn, "echo hello", ErrScriptExtension},
		{dn, "logon.ps1", ErrScriptExtension},
		{dn, "@echo off\nnet use H: x.bat", ErrScriptChemin},
		{dn, `\\srv\netlogon\logon.bat`, ErrScriptChemin},
		{dn, `C:\logon.bat`, ErrScriptChemin},
		{dn, `..\logon.bat`, ErrScriptChemin},
	}
	for _, c := range cases {
		p := &ScriptParams{UserDN: c.dn, Script: c.script}
		if err := p.Validate(); !errors.Is(err, c.want) {
			t.Errorf("Validate(%q, %q) = %v, want %v", c.dn, c.script, err, c.want)
		}
	}
}

// TestValidateScriptPathResolved checks the name left once variables are resolved.
func TestValidateScriptPathResolved(t *testing.T) {
	for _, script := range []string{"%UNKNOWN%.bat", `\\srv\homes\j.durand.bat`} {
		if err := validateScriptPath(script); !errors.Is(err, ErrScriptChemin) {
			t.Errorf("validateScriptPath(%q) = %v, want ErrScriptChemin", script, err)
		}
	}
}

// TestResoudreVariablesScript vérifie la substitution des variables.
func TestResoudreVariablesScript(t *testing.T) {
	cas := []struct {
		contenu string
		user    *User
		attendu string
	}{
		{
			"echo %USERNAME%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand"},
			"echo j.durand",
		},
		{
			"echo %FULLNAME%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand"},
			"echo Jean Durand",
		},
		{
			"echo %OU%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand", OU: "OU=Eleves,DC=X"},
			"echo Eleves",
		},
		{
			"echo %GROUP%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand", MemberOf: []string{"CN=Classe_6e_A,OU=Groupes,DC=X"}},
			"echo Classe_6e_A",
		},
		{
			"echo %EMAIL%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand", Email: "jean.durand@edusync.local"},
			"echo jean.durand@edusync.local",
		},
		{
			"echo %HOMEDIR%",
			&User{SAMAccountName: "j.durand", DisplayName: "Jean Durand", OU: "OU=Eleves,DC=X"},
			"echo \\\\srv\\homes\\j.durand",
		},
		{
			"pas de variable",
			&User{SAMAccountName: "j.durand"},
			"pas de variable",
		},
	}
	for _, c := range cas {
		got := resoudreVariablesScript(c.contenu, c.user)
		if got != c.attendu {
			t.Errorf("resoudreVariablesScript(%q) = %q, attendu %q", c.contenu, got, c.attendu)
		}
	}
}
