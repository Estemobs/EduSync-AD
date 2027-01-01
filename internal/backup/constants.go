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

var MiseEnGardeNonChiffre = "Unencrypted archive: configuration, API keys and log readable in clear text — do not copy it to a shared medium or outside a trusted machine. The vault key (secret.key) is deliberately left out."
