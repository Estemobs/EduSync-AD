package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
	"github.com/estemobs/EduSync-AD/internal/models"
)

// explorerPermissions gives the permission needed by each account action of
// the explorer. The order is the one of the buttons.
var explorerPermissions = []struct{ kind, permission string }{
	{"edit", "modify_user"},
	{"move", "move_user"},
	{"password", "reset_password"},
	{"groups", "manage_groups"},
	{"enable", "disable_account"},
	{"disable", "disable_account"},
	{"delete", "delete_user"},
}

// explorerChange is one line of the simulation.
type explorerChange struct {
	Label  string // i18n key
	Before string
	After  string
	target string // LDAP attribute or group DN
	Failed bool   // the write was refused
}

// explorerField is an editable attribute of the "edit" form.
type explorerField struct{ Attr, Label, Value string }

// explorerGroup is a line of the "groups" form.
type explorerGroup struct {
	DN, Name string
	Member   bool
}

// explorerActionView is what the explorer_action fragment shows.
type explorerActionView struct {
	Kind     string
	Step     string // "form", "check" or "done"
	User     *ad.User
	Fields   []explorerField
	OUs      []string
	Groups   []explorerGroup
	Changes  []explorerChange
	Token    string
	Password string
	Force    bool
	Notes    []string
	Failed   bool
}

// explorerPlan is a simulated action waiting for its confirmation.
type explorerPlan struct {
	token    string
	kind     string
	user     *ad.User
	form     url.Values
	password string
	changes  []explorerChange
}

func editableFields(u *ad.User) []explorerField {
	return []explorerField{
		{"displayName", "explorer.field_display_name", u.DisplayName},
		{"description", "explorer.description", u.Description},
		{"mail", "explorer.field_mail", u.Email},
		{"telephoneNumber", "explorer.field_phone", u.Telephone},
		{"department", "explorer.field_department", u.Department},
		{"title", "explorer.field_title", u.Title},
	}
}

// isOperator tells whether u is the signed-in account, which may be written
// "user", "DOMAIN\user" or "user@domain". The name before the @ may differ from
// the username.
func isOperator(operator string, u *ad.User) bool {
	upn := u.UserPrincipalName
	if !strings.Contains(operator, "@") { // signed in as user@domain all the same
		upn, _, _ = strings.Cut(upn, "@")
	}
	if upn != "" && strings.EqualFold(operator, upn) {
		return true
	}
	if _, after, ok := strings.Cut(operator, `\`); ok {
		operator = after
	}
	operator, _, _ = strings.Cut(operator, "@")
	return strings.EqualFold(operator, u.SAMAccountName)
}

// explorerActionsFor lists the actions the operator may run on the account.
func (s *Server) explorerActionsFor(sess *session, u *ad.User) []string {
	var kinds []string
	if u.Critical {
		return nil
	}
	policy := s.politique(sess)
	for _, p := range explorerPermissions {
		if refusedKind(sess, u, p.kind) != "" {
			continue
		}
		// The groups are checked one by one: the scope applies to them.
		if p.kind == "groups" && policy.Has(p.permission) || policy.Check(p.permission, u.DN) == nil {
			kinds = append(kinds, p.kind)
		}
	}
	return kinds
}

// refusedKind returns the i18n key of the reason why an action makes no sense
// on this account, or "".
func refusedKind(sess *session, u *ad.User, kind string) string {
	switch {
	case u.Critical:
		return "explorer.err_critical"
	case kind == "enable" && u.Enabled, kind == "disable" && !u.Enabled:
		return "explorer.err_no_change"
	case (kind == "disable" || kind == "delete") && isOperator(sess.Utilisateur, u):
		return "explorer.err_self"
	}
	return ""
}

func explorerPermission(kind string) string {
	for _, p := range explorerPermissions {
		if p.kind == kind {
			return p.permission
		}
	}
	return ""
}

// explorerActionForm shows the form of an action. Actions without parameters
// go straight to their simulation.
func (s *Server) explorerActionForm(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	kind := r.FormValue("kind")
	if kind == "enable" || kind == "disable" || kind == "delete" {
		s.explorerActionSimulate(w, r, sess, pool)
		return
	}
	langue := s.langue(r)
	u, err := s.explorerTarget(r.Context(), langue, sess, pool, kind, r.FormValue("dn"))
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	view := &explorerActionView{Kind: kind, Step: "form", User: u}
	switch kind {
	case "edit":
		view.Fields = editableFields(u)
	case "move":
		ous, err := pool.OUSearch(r.Context(), pool.BaseDN(), "")
		if err != nil {
			s.erreur(w, err.Error())
			return
		}
		policy := s.politique(sess)
		for _, ou := range ous {
			if !strings.EqualFold(ou.DN, u.OU) && policy.Check("move_user", u.DN, ou.DN) == nil {
				view.OUs = append(view.OUs, ou.DN)
			}
		}
		slices.Sort(view.OUs)
	case "groups":
		if view.Groups, err = s.explorerGroups(r.Context(), sess, pool, u); err != nil {
			s.erreur(w, err.Error())
			return
		}
	}
	s.renderExplorerAction(w, r, sess, view)
}

// explorerTarget reads the account again and checks that the action is allowed.
func (s *Server) explorerTarget(ctx context.Context, langue string, sess *session, pool *ad.Pool, kind, dn string) (*ad.User, error) {
	permission := explorerPermission(kind)
	if permission == "" || dn == "" {
		return nil, errors.New(Tr(langue, "erreur.formulaire"))
	}
	u, err := pool.UserGet(ctx, dn)
	if err != nil {
		return nil, err
	}
	if reason := refusedKind(sess, u, kind); reason != "" {
		return nil, errors.New(Tr(langue, reason))
	}
	policy := s.politique(sess)
	if kind == "groups" {
		if !policy.Has(permission) {
			return nil, policy.Check(permission)
		}
		return u, nil
	}
	return u, policy.Check(permission, u.DN)
}

// explorerGroups lists the groups the operator may change. Administration
// groups and those of the system containers (Domain Admins, DnsAdmins…) are left
// out, as in the CSV import.
func (s *Server) explorerGroups(ctx context.Context, sess *session, pool *ad.Pool, u *ad.User) ([]explorerGroup, error) {
	found, err := pool.GroupSearch(ctx, pool.BaseDN(), "(&(objectClass=group)(!(isCriticalSystemObject=TRUE))(!(adminCount=1)))", []string{"cn"}, 500)
	if err != nil {
		return nil, err
	}
	policy := s.politique(sess)
	var groups []explorerGroup
	for _, g := range found {
		if !inSystemContainer(g.DN, pool.BaseDN()) && policy.Check("manage_groups", g.DN) == nil {
			groups = append(groups, explorerGroup{DN: g.DN, Name: g.CN, Member: containsDN(u.MemberOf, g.DN)})
		}
	}
	slices.SortFunc(groups, func(a, b explorerGroup) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return groups, nil
}

func containsDN(list []string, dn string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, dn) })
}

var lineBreaks = strings.NewReplacer("\r", "", "\n", "")

// editChanges compares the form with the account. A field missing from the
// form is left alone; an empty one clears the attribute. A text field drops the
// line breaks: alone, that is not a change.
func editChanges(u *ad.User, form url.Values) []explorerChange {
	var changes []explorerChange
	for _, f := range editableFields(u) {
		if value := strings.TrimSpace(form.Get(f.Attr)); form.Has(f.Attr) && value != strings.TrimSpace(lineBreaks.Replace(f.Value)) {
			changes = append(changes, explorerChange{Label: f.Label, Before: f.Value, After: value, target: f.Attr})
		}
	}
	return changes
}

// groupChanges compares the ticked groups with the current ones. Only the
// groups shown in the form can change.
func groupChanges(groups []explorerGroup, ticked []string) []explorerChange {
	var changes []explorerChange
	for _, g := range groups {
		switch want := containsDN(ticked, g.DN); {
		case want && !g.Member:
			changes = append(changes, explorerChange{Label: "explorer.group_add", After: g.Name, target: g.DN})
		case !want && g.Member:
			changes = append(changes, explorerChange{Label: "explorer.group_remove", Before: g.Name, target: g.DN})
		}
	}
	return changes
}

// planExplorerAction computes what an action would change, without writing.
// password is the one of a previous simulation, empty the first time.
func (s *Server) planExplorerAction(ctx context.Context, langue string, sess *session, pool *ad.Pool, kind, dn string, form url.Values, password string) (*explorerPlan, error) {
	u, err := s.explorerTarget(ctx, langue, sess, pool, kind, dn)
	if err != nil {
		return nil, err
	}
	plan := &explorerPlan{kind: kind, user: u, form: form}
	switch kind {
	case "edit":
		plan.changes = editChanges(u, form)
	case "move":
		target, err := pool.OUGet(ctx, form.Get("ou"))
		if err != nil {
			return nil, err
		}
		if err := s.politique(sess).Check("move_user", u.DN, target.DN); err != nil {
			return nil, err
		}
		if strings.EqualFold(target.DN, u.OU) {
			break
		}
		if _, err := pool.UserGet(ctx, movedDN(u, target.DN)); err == nil {
			return nil, errors.New(Tr(langue, "explorer.err_name_taken"))
		}
		plan.changes = []explorerChange{{Label: "explorer.ou", Before: u.OU, After: target.DN, target: target.DN}}
	case "password":
		policy := s.explorerPolicy(form)
		if plan.password = password; plan.password == "" {
			plan.password = form.Get("password")
		}
		if plan.password == "" {
			if plan.password, err = policy.Generate(); err != nil {
				return nil, err
			}
		}
		if err := policy.Validate(plan.password, u.SAMAccountName, u.GivenName, u.SN); err != nil {
			return nil, err
		}
		plan.changes = []explorerChange{{Label: "explorer.new_password", After: plan.password}}
	case "groups":
		groups, err := s.explorerGroups(ctx, sess, pool, u)
		if err != nil {
			return nil, err
		}
		plan.changes = groupChanges(groups, form["groups"])
	case "enable":
		plan.changes = []explorerChange{{Label: "explorer.state", Before: Tr(langue, "explorer.disabled"), After: Tr(langue, "explorer.enabled")}}
	case "disable":
		plan.changes = []explorerChange{{Label: "explorer.state", Before: Tr(langue, "explorer.enabled"), After: Tr(langue, "explorer.disabled")}}
	case "delete":
		plan.changes = []explorerChange{{Label: "explorer.act_delete", Before: u.DN}}
	}
	if len(plan.changes) == 0 {
		return nil, errors.New(Tr(langue, "explorer.err_no_change"))
	}
	return plan, nil
}

func (s *Server) explorerPolicy(form url.Values) ad.PasswordPolicy {
	cfg, _ := config.Load(s.opts.ConfigPath)
	if form.Get("policy") == "personnel" {
		return s.configPolicyToADPolicy(cfg.PolitiqueMDPPersonnel)
	}
	return s.configPolicyToADPolicy(cfg.PolitiqueMDPEleve)
}

// movedDN is the DN of the account once moved to ou.
func movedDN(u *ad.User, ou string) string {
	return strings.TrimSuffix(u.DN, u.OU) + ou
}

// explorerActionSimulate shows the changes and keeps them for the confirmation.
func (s *Server) explorerActionSimulate(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	if err := r.ParseForm(); err != nil {
		s.erreur(w, Tr(s.langue(r), "erreur.formulaire"))
		return
	}
	plan, err := s.planExplorerAction(r.Context(), s.langue(r), sess, pool, r.PostForm.Get("kind"), r.PostForm.Get("dn"), r.PostForm, "")
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	plan.token = nouveauJeton()
	s.mu.Lock()
	if stored, ok := s.sessions[s.getSessionID(r)]; ok {
		stored.ExplorerPlan = plan
	}
	s.mu.Unlock()
	s.renderExplorerAction(w, r, sess, &explorerActionView{
		Kind: plan.kind, Step: "check", User: plan.user, Changes: plan.changes, Token: plan.token,
		Force: plan.form.Get("force_change") == "1",
	})
}

// explorerActionExecute runs the simulated action, once, if the account did
// not change since the simulation.
func (s *Server) explorerActionExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	langue := s.langue(r)
	sid := s.getSessionID(r)
	s.mu.Lock()
	var plan *explorerPlan
	if stored, ok := s.sessions[sid]; ok && stored.ExplorerPlan != nil && stored.ExplorerPlan.token == r.FormValue("token") {
		plan = stored.ExplorerPlan
		// A wrong confirmation keeps the plan, so that it can be typed again.
		if plan.kind != "delete" || strings.EqualFold(strings.TrimSpace(r.FormValue("confirm")), plan.user.SAMAccountName) {
			stored.ExplorerPlan = nil
		} else {
			s.mu.Unlock()
			s.erreur(w, Tr(langue, "explorer.err_confirm"))
			return
		}
	}
	s.mu.Unlock()
	if plan == nil {
		s.erreur(w, Tr(langue, "explorer.err_no_plan"))
		return
	}

	fresh, err := s.planExplorerAction(r.Context(), langue, sess, pool, plan.kind, plan.user.DN, plan.form, plan.password)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	if fresh.user.SAMAccountName != plan.user.SAMAccountName || !reflect.DeepEqual(fresh.changes, plan.changes) {
		s.erreur(w, Tr(langue, "explorer.err_changed"))
		return
	}

	defer pool.InvalidateCache() // requireAuth leaves the explorer routes out
	view := &explorerActionView{Kind: plan.kind, Step: "done", User: plan.user, Changes: plan.changes}
	s.runExplorerPlan(r.Context(), sid, sess, pool, fresh, view)
	s.renderExplorerAction(w, r, sess, view)
}

// runExplorerPlan writes to the directory and logs each operation.
func (s *Server) runExplorerPlan(ctx context.Context, sid string, sess *session, pool *ad.Pool, plan *explorerPlan, view *explorerActionView) {
	u := plan.user
	record := func(action, detail string, err error, fill func(*models.ActionLogEntry)) {
		entry := nouvelleEntree(action, u.SAMAccountName, "succes", detail)
		if err != nil {
			entry.Resultat, entry.Detail = "echec", err.Error()
			view.Failed = true
			view.Notes = append(view.Notes, err.Error())
		}
		entry.Utilisateur, entry.Domaine = sess.Utilisateur, sess.Domaine
		if fill != nil {
			fill(&entry)
		}
		if s.journal != nil {
			_ = s.journal.Record(entry)
		}
	}
	note := func(err error) {
		if err != nil {
			view.Notes = append(view.Notes, err.Error())
		}
	}

	switch plan.kind {
	case "edit":
		var updates []ad.AttributeUpdate
		var details []string
		for _, c := range plan.changes {
			update := ad.AttributeUpdate{Nom: c.target}
			if c.After != "" {
				update.Valeurs = []string{c.After}
			}
			updates = append(updates, update)
			details = append(details, fmt.Sprintf("%s: %q -> %q", c.target, c.Before, c.After))
		}
		record("modification_attribut", strings.Join(details, " ; "), pool.UserSetAttributes(ctx, u.DN, updates), nil)
	case "move":
		target := plan.changes[0].target
		record("deplacement_compte", "", pool.UserMove(ctx, u.DN, target), func(e *models.ActionLogEntry) {
			e.OUSource, e.OUDestination = u.OU, target
		})
	case "password":
		force := plan.form.Get("force_change") == "1"
		results, err := pool.PasswordResetBulk(ctx, ad.PasswordResetParams{
			TargetDN: u.DN, NewPassword: plan.password, Policy: s.explorerPolicy(plan.form), ForceChange: force,
		})
		if err == nil && len(results) != 1 {
			err = fmt.Errorf("%d accounts found for %s", len(results), u.DN)
		}
		if err == nil && results[0].Error != "" {
			err = errors.New(results[0].Error)
		}
		// Never the password itself in the log.
		record("reinitialisation_mdp", fmt.Sprintf("AD Explorer, change at next sign-in: %v", force), err, nil)
		if err == nil {
			view.Password = plan.password
			keeper := &passwordKeeper{open: s.ouvrirCoffreUI}
			defer keeper.close()
			if text := keeper.keep(u.SAMAccountName, plan.password); text != "" {
				view.Notes = append(view.Notes, text)
			}
		}
	case "groups":
		for i, c := range plan.changes {
			var err error
			if c.Label == "explorer.group_add" {
				err = pool.UserAddToGroup(ctx, u.DN, c.target)
				record("ajout_groupe", c.target, err, nil)
			} else {
				err = pool.UserRemoveFromGroup(ctx, u.DN, c.target)
				record("retrait_groupe", c.target, err, nil)
			}
			view.Changes[i].Failed = err != nil
		}
	case "enable":
		err := pool.UserEnable(ctx, u.DN, true)
		record("activation_compte", "", err, nil)
		if err == nil {
			note(s.forgetPlannedDeletion(sess, u, "Account enabled in the AD Explorer"))
		}
	case "disable":
		record("desactivation_compte", "", pool.UserEnable(ctx, u.DN, false), nil)
	case "delete":
		err := pool.UserDelete(ctx, u.DN)
		record("suppression_compte", "Deleted "+u.DN, err, nil)
		if err == nil {
			note(s.forgetPlannedDeletion(nil, u, ""))
			note(s.forgetPassword(u.SAMAccountName))
		}
	}
}

// forgetPlannedDeletion takes the account out of the planned deletions. With a
// session, the cancellation is logged.
func (s *Server) forgetPlannedDeletion(sess *session, u *ad.User, reason string) error {
	if s.journal == nil {
		return nil
	}
	pending, err := s.journal.ListPendingDeletions()
	for _, p := range pending {
		if !strings.EqualFold(p.UserDN, u.DN) {
			continue
		}
		err = errors.Join(err, s.journal.RemovePendingDeletion(p.ID))
		if sess != nil {
			s.recordDeletion(sess, "annulation_suppression", p.SAMAccountName, "succes", reason)
		}
	}
	return err
}

func (s *Server) renderExplorerAction(w http.ResponseWriter, r *http.Request, sess *session, view *explorerActionView) {
	d := s.donnees(r, Tr(s.langue(r), "explorer.act_"+view.Kind))
	d.ExplorerAction = view
	d.LDAPFallback = sess.LDAPFallback
	s.rendreFragment(w, http.StatusOK, "explorer_action.html", d)
}
