package ui

import "strings"

// EntreeMenu is one link of the module menu.
type EntreeMenu struct {
	Chemin string // route, e.g. /app/users
	Cle    string // i18n key of the label (the page title)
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
		{"/app/users", "users.titre"},
		{"/app/departs", "departs.titre"},
		{"/app/password", "pwd.titre"},
		{"/app/migration", "migration.titre"},
		{"/app/explorer", "explorer.titre"},
		{"/app/group-templates", "gt.titre"},
		{"/app/vault", "vault.titre"},
	}},
	{Cle: "nav.groupe.postes", Entrees: []EntreeMenu{
		{"/app/profils", "profils.titre"},
		{"/app/homedirs", "homedirs.titre"},
		{"/app/quotas", "quotas.titre"},
		{"/app/class-spaces", "classspaces.titre"},
		{"/app/logon-scripts", "logonscripts.titre"},
		{"/app/logon-hours", "logonhours.titre"},
		{"/app/rds", "rds.titre"},
	}},
	{Cle: "nav.groupe.donnees", Entrees: []EntreeMenu{
		{"/app/export", "export.titre"},
		{"/app/label", "label.titre"},
		{"/app/photos", "photos.titre"},
		{"/app/advanced-io", "advio.titre"},
		{"/app/ad-cache", "adcache.titre"},
	}},
	{Cle: "nav.groupe.cloud", Entrees: []EntreeMenu{
		{"/app/m365", "m365.titre"},
		{"/app/exchange", "exchange.titre"},
		{"/app/portal", "portal.titre"},
		{"/app/api", "api.titre"},
		{"/app/assistant", "assistant.titre"},
	}},
	{Cle: "nav.groupe.administration", Entrees: []EntreeMenu{
		{"/app/audit", "audit.titre"},
		{"/app/progress", "progress.titre"},
		{"/app/compliance", "compliance.titre"},
		{"/app/rbac", "rbac.titre"},
		{"/app/multisite", "multisite.titre"},
		{"/app/backup", "backup.titre"},
		{"/app/parametres", "parametres.titre"},
		{"/app/updater/check", "updater.titre"},
	}},
}

// menuActif reports whether the current path belongs to a menu entry.
func menuActif(courant, chemin string) bool {
	return courant == chemin || strings.HasPrefix(courant, chemin+"/")
}
