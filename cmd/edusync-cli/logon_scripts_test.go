package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLogonScriptsSimulate(t *testing.T) {
	out, err := execution(t, "logon-scripts", "simulate",
		"--user-dn", "CN=Jean Dupont,OU=Users,DC=X",
		"--script", "logon.bat")
	if err != nil {
		t.Fatalf("logon-scripts simulate: %v", err)
	}
	if !strings.Contains(out, "CN=Jean Dupont,OU=Users,DC=X") {
		t.Errorf("user-dn absent: %s", out)
	}
	if !strings.Contains(out, "logon.bat") {
		t.Errorf("script absent: %s", out)
	}
	if !strings.Contains(out, "attente_ad") {
		t.Errorf("statut attendu attente_ad: %s", out)
	}
}

func TestLogonScriptsSimulateJSON(t *testing.T) {
	out, err := execution(t, "logon-scripts", "simulate",
		"--user-dn", "CN=Jean Dupont,OU=Users,DC=X",
		"--script", "logon.cmd",
		"--json")
	if err != nil {
		t.Fatalf("logon-scripts simulate --json: %v", err)
	}
	var r struct {
		UserDN   string `json:"UserDN"`
		Script   string `json:"Script"`
		Statut   string `json:"Statut"`
		Detaille string `json:"Detaille"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("sortie non JSON: %v\n%s", err, out)
	}
	if r.UserDN != "CN=Jean Dupont,OU=Users,DC=X" {
		t.Errorf("UserDN = %q", r.UserDN)
	}
	if r.Script != "logon.cmd" {
		t.Errorf("Script = %q, attendu logon.cmd", r.Script)
	}
	if r.Statut != "attente_ad" {
		t.Errorf("Statut = %q, attendu attente_ad", r.Statut)
	}
}

func TestLogonScriptsExecute(t *testing.T) {
	out, err := execution(t, "logon-scripts", "execute",
		"--user-dn", "CN=Jean Dupont,OU=Users,DC=X",
		"--script", "logon.vbs")
	if err != nil {
		t.Fatalf("logon-scripts execute: %v", err)
	}
	if !strings.Contains(out, "logon.vbs") {
		t.Errorf("script absent: %s", out)
	}
	if !strings.Contains(out, "attente_ad") {
		t.Errorf("statut attendu attente_ad: %s", out)
	}
}

func TestLogonScriptsSansSousCommande(t *testing.T) {
	_, err := execution(t, "logon-scripts")
	if err == nil {
		t.Fatal("sous-commande manquante doit échouer")
	}
}

func TestLogonScriptsSansUserDN(t *testing.T) {
	_, err := execution(t, "logon-scripts", "simulate")
	if err == nil {
		t.Fatal("--user-dn manquant doit échouer")
	}
}

func TestLogonScriptsNomRefuse(t *testing.T) {
	for _, script := range []string{"", "echo hello", "logon.ps1"} {
		for _, action := range []string{"simulate", "execute"} {
			if _, err := execution(t, "logon-scripts", action,
				"--user-dn", "CN=Test,OU=Users,DC=X", "--script", script); err == nil {
				t.Errorf("%s --script %q doit échouer", action, script)
			}
		}
	}
}
