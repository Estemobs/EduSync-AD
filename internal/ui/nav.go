package ui

import "strings"

// EntreeMenu is one link of the module menu.
type EntreeMenu struct {
	Chemin string // route, e.g. /app/users
	Cle    string // i18n key of the label (the page title)
	Menu   string // optional shorter i18n key for the menu, when the title is long
}

// GroupeMenu groups related modules under one heading.
type GroupeMenu struct {
	Cle     string
	Entrees []EntreeMenu
}

// menuModules lists every module page, so each one is reachable from the
// desktop app (the Wails webview has no address bar).
var menuModules = []GroupeMenu{
	{Cle: "nav.groupe.comptes", Entrees: []EntreeMenu{
		{Chemin: "/app/users", Cle: "users.titre"},
		{Chemin: "/app/departs", Cle: "departs.titre"},
		{Chemin: "/app/password", Cle: "pwd.titre"},
		{Chemin: "/app/migration", Cle: "migration.titre"},
		{Chemin: "/app/explorer", Cle: "explorer.titre"},
		{Chemin: "/app/group-templates", Cle: "gt.titre"},
		{Chemin: "/app/vault", Cle: "vault.titre", Menu: "nav.court.vault"},
	}},
	{Cle: "nav.groupe.postes", Entrees: []EntreeMenu{
		{Chemin: "/app/profils", Cle: "profils.titre"},
		{Chemin: "/app/homedirs", Cle: "homedirs.titre"},
		{Chemin: "/app/quotas", Cle: "quotas.titre"},
		{Chemin: "/app/class-spaces", Cle: "classspaces.titre"},
		{Chemin: "/app/logon-scripts", Cle: "logonscripts.titre"},
		{Chemin: "/app/logon-hours", Cle: "logonhours.titre"},
		{Chemin: "/app/rds", Cle: "rds.titre"},
	}},
	{Cle: "nav.groupe.donnees", Entrees: []EntreeMenu{
		{Chemin: "/app/export", Cle: "export.titre"},
		{Chemin: "/app/label", Cle: "label.titre", Menu: "nav.court.label"},
		{Chemin: "/app/photos", Cle: "photos.titre"},
		{Chemin: "/app/advanced-io", Cle: "advio.titre"},
		{Chemin: "/app/ad-cache", Cle: "adcache.titre"},
	}},
	{Cle: "nav.groupe.cloud", Entrees: []EntreeMenu{
		{Chemin: "/app/m365", Cle: "m365.titre"},
		{Chemin: "/app/exchange", Cle: "exchange.titre"},
		{Chemin: "/app/portal", Cle: "portal.titre"},
		{Chemin: "/app/api", Cle: "api.titre"},
		{Chemin: "/app/assistant", Cle: "assistant.titre"},
	}},
	{Cle: "nav.groupe.administration", Entrees: []EntreeMenu{
		{Chemin: "/app/audit", Cle: "audit.titre"},
		{Chemin: "/app/progress", Cle: "progress.titre"},
		{Chemin: "/app/compliance", Cle: "compliance.titre"},
		{Chemin: "/app/rbac", Cle: "rbac.titre"},
		{Chemin: "/app/multisite", Cle: "multisite.titre"},
		{Chemin: "/app/backup", Cle: "backup.titre"},
		{Chemin: "/app/parametres", Cle: "parametres.titre"},
		{Chemin: "/app/updater/check", Cle: "updater.titre"},
	}},
}

// menuActif reports whether the current path belongs to a menu entry.
func menuActif(courant, chemin string) bool {
	return courant == chemin || strings.HasPrefix(courant, chemin+"/")
}

// groupeActif reports whether the current page is one of the group's entries,
// so that group starts unfolded in the menu.
func groupeActif(courant string, g GroupeMenu) bool {
	for _, e := range g.Entrees {
		if menuActif(courant, e.Chemin) {
			return true
		}
	}
	return false
}

// libelleMenu returns the i18n key shown in the menu for an entry.
func libelleMenu(e EntreeMenu) string {
	if e.Menu != "" {
		return e.Menu
	}
	return e.Cle
}
