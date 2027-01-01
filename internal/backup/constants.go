// Package backup implements the backup and restore of EduSync AD.
//
// Constants for the sections of the archive (shared with Python).
package backup

const (
	// Sections of the archive
	SectionConfiguration = "configuration"
	SectionJournal       = "journal"
	SectionCoffre        = "coffre"
	SectionModeles       = "modeles"
	SectionCertificats   = "certificats"
	SectionRGPD          = "rgpd"
	SectionMeta          = "meta"
)

// Sections in display order.
var Sections = []string{
	SectionConfiguration,
	SectionJournal,
	SectionCoffre,
	SectionModeles,
	SectionCertificats,
	SectionRGPD,
	SectionMeta,
}

// Template files (left out of the configuration section).
var FichiersModeles = []string{"label_templates.json", "group_templates.json"}

var MiseEnGardeNonChiffre = "Archive non chiffrée : configuration, clés API et journal accessibles en clair — ne la copiez ni sur support partagé ni hors poste de confiance. La clé du coffre (secret.key) est volontairement exclue."
