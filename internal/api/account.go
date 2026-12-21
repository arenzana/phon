// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"net/http"

	"phon/internal/auth"
	"phon/internal/store"
)

// deleteMe deletes the caller's account and everything of theirs:
// subscriptions, positions, Queue and Inbox, rules, settings, passkeys,
// sessions, access codes, push endpoints, AI keys and usage, debug log.
// The last admin cannot delete themselves. The App Review demo account is
// wiped back to its starting state and signed out everywhere instead, so the
// next reviewer can still sign in with its access code.
func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request, user int64) error {
	if s.IsDemo != nil && s.ResetDemo != nil && s.IsDemo(user) {
		if err := s.ResetDemo(); err != nil {
			return err
		}
		if err := s.Store.DeleteSessions(user); err != nil {
			return err
		}
		s.Log.Info("account: demo account reset by its user", "user", user)
	} else {
		err := s.Store.DeleteUser(user)
		if errors.Is(err, store.ErrLastAdmin) {
			return apiError{http.StatusConflict, "you are the only admin: make someone else an admin before deleting your account"}
		}
		if err != nil {
			return err
		}
		s.Log.Info("account: deleted by its user", "user", user)
	}
	s.changed(user)
	for _, n := range []string{auth.CookieName, auth.OldCookieName} {
		http.SetCookie(w, &http.Cookie{Name: n, Path: "/", MaxAge: -1, HttpOnly: true,
			Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", SameSite: http.SameSiteLaxMode})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// adminAppReview creates the App Review demo account, or resets it.
func (s *Server) adminAppReview(w http.ResponseWriter, r *http.Request, _ int64) error {
	if s.AppReviewSetup == nil {
		return apiError{http.StatusNotImplemented, "not available on this server"}
	}
	res, err := s.AppReviewSetup()
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}
