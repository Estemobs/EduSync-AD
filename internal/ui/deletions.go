package ui

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/estemobs/EduSync-AD/internal/ad"
	"github.com/estemobs/EduSync-AD/internal/config"
)

// deletionLine is a row of the planned deletions table.
type deletionLine struct {
	ID     int64
	SAM    string
	Name   string
	DN     string
	Due    string
	Ready  bool // the delay is over and, once checked, the account can go
	Detail string
}

// DeletionsReady counts the accounts that the next step would delete.
func (d PageData) DeletionsReady() int {
	n := 0
	for _, line := range d.Deletions {
		if line.Ready {
			n++
		}
	}
	return n
}

// departParams reads the departure form and adds the archive OU of the settings.
func (s *Server) departParams(r *http.Request) (ad.DepartParams, error) {
	params := ad.DepartParams{
		UserDN: strings.TrimSpace(r.FormValue("user_dn")),
		Mode:   ad.DepartMode(r.FormValue("mode")),
		Motif:  r.FormValue("motif"),
	}
	params.DelaiJours, _ = strconv.Atoi(r.FormValue("delai_jours"))
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		return params, fmt.Errorf("%s: %w", Tr(s.langue(r), "erreur.config"), err)
	}
	params.ArchiveOU = cfg.OUArchive
	if params.Mode == ad.DepartModeDiffere && params.ArchiveOU == "" {
		return params, errors.New(Tr(s.langue(r), "departs.archive_ou_missing"))
	}
	return params, nil
}

// plannedDeletions lists the planned deletions, the oldest first.
func (s *Server) plannedDeletions(cfg config.AppConfig) ([]deletionLine, error) {
	if s.journal == nil {
		return nil, nil
	}
	pending, err := s.journal.ListPendingDeletions()
	if err != nil {
		return nil, err
	}
	lines := make([]deletionLine, 0, len(pending))
	for _, p := range pending {
		line := deletionLine{ID: p.ID, SAM: p.SAMAccountName, Name: p.NomComplet, DN: p.UserDN}
		if due, err := p.DueAt(cfg.DelaiSuppressionJours); err != nil {
			line.Due = "?" // never due: better keep an account than delete it too early
		} else {
			line.Due = due.Local().Format("2006-01-02")
			line.Ready = !time.Now().Before(due)
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// updatePlannedDeletions follows an executed departure: an archived account
// enters the list, a reactivated one leaves it.
func (s *Server) updatePlannedDeletions(sid string, sess *session, params ad.DepartParams, result *ad.DepartResult) {
	if s.journal == nil {
		return
	}
	var err error
	switch {
	case params.Mode == ad.DepartModeDiffere && result.Statut == "succes":
		err = s.journal.RecordPendingDeletion(result.UserDN, result.SAMAccountName, result.DisplayName, sid, result.DelaiJours)
	case params.Mode == ad.DepartModeRestaurer && result.Statut != "echec":
		pending, listErr := s.journal.ListPendingDeletions()
		err = listErr
		for _, p := range pending {
			if strings.EqualFold(p.UserDN, result.UserDN) {
				err = errors.Join(err, s.journal.RemovePendingDeletion(p.ID))
				s.recordDeletion(sess, "annulation_suppression", p.SAMAccountName, "succes", "Account reactivated")
			}
		}
	}
	if err != nil {
		result.Detail += " ; planned deletions not updated: " + err.Error()
	}
}

func (s *Server) recordDeletion(sess *session, action, sam, result, detail string) {
	entree := nouvelleEntree(action, sam, result, detail)
	entree.Utilisateur = sess.Utilisateur
	entree.Domaine = sess.Domaine
	_ = s.journal.Record(entree)
}

// checkedDeletions returns the ticked lines. Ready is only kept for the
// accounts that are due and that the directory confirms as deletable.
func (s *Server) checkedDeletions(r *http.Request, pool *ad.Pool) ([]deletionLine, error) {
	lines, err := s.tickedDeletions(r)
	if err != nil {
		return nil, err
	}
	langue := s.langue(r)
	for i := range lines {
		if !lines[i].Ready {
			lines[i].Detail = Tr(langue, "pending.not_due")
			continue
		}
		if err := pool.DeletionCheck(r.Context(), lines[i].DN, lines[i].SAM); err != nil {
			lines[i].Ready, lines[i].Detail = false, err.Error()
			continue
		}
		lines[i].Detail = Tr(langue, "pending.ready")
	}
	return lines, nil
}

// tickedDeletions reads the ticked lines from the list again: a line removed
// in the meantime is ignored.
func (s *Server) tickedDeletions(r *http.Request) ([]deletionLine, error) {
	if err := r.ParseForm(); err != nil {
		return nil, errors.New(Tr(s.langue(r), "erreur.formulaire"))
	}
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	lines, err := s.plannedDeletions(cfg)
	if err != nil {
		return nil, err
	}
	lines = slices.DeleteFunc(lines, func(l deletionLine) bool {
		return !slices.Contains(r.Form["ids"], strconv.FormatInt(l.ID, 10))
	})
	if len(lines) == 0 {
		return nil, errors.New(Tr(s.langue(r), "pending.nothing"))
	}
	return lines, nil
}

func (s *Server) renderDeletions(w http.ResponseWriter, r *http.Request, step string, lines []deletionLine) {
	d := s.donnees(r, Tr(s.langue(r), "departs.titre"))
	d.Deletions, d.DeletionStep = lines, step
	s.rendreFragment(w, http.StatusOK, "departs_pending.html", d)
}

// deletionsSimulate shows what the deletion would do, without writing.
func (s *Server) deletionsSimulate(w http.ResponseWriter, r *http.Request, _ *session, pool *ad.Pool) {
	lines, err := s.checkedDeletions(r, pool)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.renderDeletions(w, r, "check", lines)
}

// deletionsExecute deletes the confirmed accounts, after the same checks.
func (s *Server) deletionsExecute(w http.ResponseWriter, r *http.Request, sess *session, pool *ad.Pool) {
	lines, err := s.checkedDeletions(r, pool)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	for i := range lines {
		line := &lines[i]
		if !line.Ready {
			s.recordDeletion(sess, "suppression_compte", line.SAM, "echec", line.Detail)
			continue
		}
		if err := pool.UserDelete(r.Context(), line.DN); err != nil {
			line.Ready, line.Detail = false, err.Error()
			s.recordDeletion(sess, "suppression_compte", line.SAM, "echec", line.Detail)
			continue
		}
		line.Detail = Tr(s.langue(r), "pending.deleted")
		detail := "Deleted " + line.DN
		// No password to recover for an account that no longer exists.
		if err := errors.Join(s.journal.RemovePendingDeletion(line.ID), s.forgetPassword(line.SAM)); err != nil {
			detail += " ; " + err.Error()
			line.Detail += " ; " + err.Error()
		}
		s.recordDeletion(sess, "suppression_compte", line.SAM, "succes", detail)
	}
	s.renderDeletions(w, r, "done", lines)
}

// deletionsCancel takes the ticked accounts out of the list. They stay
// disabled in the archive OU.
func (s *Server) deletionsCancel(w http.ResponseWriter, r *http.Request, sess *session, _ *ad.Pool) {
	lines, err := s.tickedDeletions(r)
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	for _, line := range lines {
		if err := s.journal.RemovePendingDeletion(line.ID); err != nil {
			s.erreur(w, err.Error())
			return
		}
		s.recordDeletion(sess, "annulation_suppression", line.SAM, "succes", "Kept in "+line.DN)
	}
	cfg, err := config.Load(s.opts.ConfigPath)
	if err == nil {
		lines, err = s.plannedDeletions(cfg)
	}
	if err != nil {
		s.erreur(w, err.Error())
		return
	}
	s.renderDeletions(w, r, "", lines)
}
