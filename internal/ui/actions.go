package ui

// actionTypes lists the action types written to the log. The stored codes are
// French and must not change: existing logs, filters and the API use them.
// Each one has an "action.<code>" text in the dictionary.
var actionTypes = []string{
	"connexion", "deconnexion", "refus_rbac",
	"creation_utilisateur", "reinitialisation_mdp", "migration", "depart", "suppression_compte", "annulation_suppression",
	"modification_attribut", "deplacement_compte", "activation_compte", "desactivation_compte", "ajout_groupe", "retrait_groupe",
	"profil_utilisateur", "home_dir", "logon_hours", "script_logon", "photo",
	"class_spaces_config", "class_spaces_creation_script", "class_spaces_marquer_sync", "class_spaces_sync_script",
	"export_csv", "export_etiquettes", "export_trombinoscope",
	"adv_io_import", "ad_cache_sync",
	"portail_code", "portail_consultation", "portail_reinitialisation", "portail_demande_compte",
	"rds_config", "exchange_config", "m365_config", "rbac_ajout", "multisite_ajout",
	"sauvegarde", "restauration", "restauration_appliquee",
}

// actionLabel returns the text of an action type, or its code when unknown
// (logs written by the former Python version).
func actionLabel(langue, code string) string {
	return labelOrCode(langue, "action.", code)
}

// resultLabel returns the text of an action result, or its code when unknown.
func resultLabel(langue, code string) string {
	return labelOrCode(langue, "statut.", code)
}

func labelOrCode(langue, prefix, code string) string {
	if text := Tr(langue, prefix+code); text != prefix+code {
		return text
	}
	return code
}
