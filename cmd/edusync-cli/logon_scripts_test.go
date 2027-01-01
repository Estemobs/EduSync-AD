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
		t.Errorf("user-dn missing: %s", out)
	}
	if !strings.Contains(out, "logon.bat") {
		t.Errorf("script missing: %s", out)
	}
	if !strings.Contains(out, "attente_ad") {
		t.Errorf("expected status attente_ad: %s", out)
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
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if r.UserDN != "CN=Jean Dupont,OU=Users,DC=X" {
		t.Errorf("UserDN = %q", r.UserDN)
	}
	if r.Script != "logon.cmd" {
		t.Errorf("Script = %q, expected logon.cmd", r.Script)
	}
	if r.Statut != "attente_ad" {
		t.Errorf("Statut = %q, expected attente_ad", r.Statut)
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
		t.Errorf("script missing: %s", out)
	}
	if !strings.Contains(out, "attente_ad") {
		t.Errorf("expected status attente_ad: %s", out)
	}
}

func TestLogonScriptsSansSousCommande(t *testing.T) {
	_, err := execution(t, "logon-scripts")
	if err == nil {
		t.Fatal("a missing subcommand must fail")
	}
}

func TestLogonScriptsSansUserDN(t *testing.T) {
	_, err := execution(t, "logon-scripts", "simulate")
	if err == nil {
		t.Fatal("a missing --user-dn must fail")
	}
}

func TestLogonScriptsNomRefuse(t *testing.T) {
	for _, script := range []string{"", "echo hello", "logon.ps1"} {
		for _, action := range []string{"simulate", "execute"} {
			if _, err := execution(t, "logon-scripts", action,
				"--user-dn", "CN=Test,OU=Users,DC=X", "--script", script); err == nil {
				t.Errorf("%s --script %q must fail", action, script)
			}
		}
	}
}
