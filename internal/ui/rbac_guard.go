package ui

import (
	"html"
	"net/http"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/rbac"
)

// politique returns the operator's RBAC policy (M26). With no active
// delegation everyone is super-admin, as in the Python version. An
// unreadable delegations.json fails closed (read-only).
func (s *Server) politique(sess *session) *rbac.Policy {
	return s.politiquePour(sess.Utilisateur, sess.Domaine)
}

// politiquePour builds the policy of an operator; unreadable delegations
// fail closed (read-only).
func (s *Server) politiquePour(utilisateur, domaine string) *rbac.Policy {
	s.delegationsMu.Lock()
	defer s.delegationsMu.Unlock()
	p, err := rbac.BuildPolicy(utilisateur, domaine, s.cheminDelegations())
	if err != nil {
		return &rbac.Policy{Operator: utilisateur, Domain: domaine, Role: rbac.LectureSeule,
			Source: "délégations illisibles : " + err.Error()}
	}
	return p
}

// exiger wraps a session handler: the request is refused unless the
// operator's role grants permission.
func (s *Server) exiger(permission string, handler func(http.ResponseWriter, *http.Request, *session)) func(http.ResponseWriter, *http.Request, *session) {
	return func(w http.ResponseWriter, r *http.Request, sess *session) {
		if err := s.politique(sess).Check(permission); err != nil {
			s.refuser(w, r, sess, permission, err)
			return
		}
		handler(w, r, sess)
	}
}

// exigerAD is exiger for handlers that also need the AD pool.
func (s *Server) exigerAD(permission string, handler func(http.ResponseWriter, *http.Request, *session, *ad.Pool)) func(http.ResponseWriter, *http.Request, *session, *ad.Pool) {
	return func(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
		if err := s.politique(sess).Check(permission); err != nil {
			s.refuser(w, r, sess, permission, err)
			return
		}
		handler(w, r, sess, pool)
	}
}

// refuser answers 403 and records the refusal in the journal.
func (s *Server) refuser(w http.ResponseWriter, r *http.Request, sess *session, permission string, err error) {
	entree := nouvelleEntree("refus_rbac", "", "echec", r.Method+" "+r.URL.Path+" : "+permission)
	entree.Utilisateur = sess.Utilisateur
	entree.Domaine = sess.Domaine
	if s.journal != nil {
		_ = s.journal.Record(entree)
	}

	langue := s.langue(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	message := html.EscapeString(Tr(langue, "rbac.refuse")) + `<br><span class="text-xs">` + html.EscapeString(err.Error()) + `</span>`
	if r.Header.Get("HX-Request") == "true" {
		_, _ = w.Write([]byte(`<p class="text-sm text-rose-600 dark:text-rose-400">` + message + `</p>`))
		return
	}
	_, _ = w.Write([]byte(`<!DOCTYPE html><html lang="` + html.EscapeString(langue) + `"><head><meta charset="utf-8"><title>403</title></head>` +
		`<body style="font-family:system-ui;padding:2rem"><p>` + message + `</p><p><a href="/app">` + html.EscapeString(Tr(langue, "nav.tableau_bord")) + `</a></p></body></html>`))
}

// garderAccesAdmin refuses a delegation change after which the current
// operator would lose the "admin" permission: adding the first delegate
// otherwise turns every unlisted operator, including the one editing,
// read-only, with no way back from the UI.
func (s *Server) garderAccesAdmin(sess *session, grants []rbac.Grant) bool {
	return rbac.PolicyForGrants(sess.Utilisateur, sess.Domaine, grants).Has("admin")
}
