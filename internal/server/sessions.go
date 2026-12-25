package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hayone1/gitopsify/pkg/config"
)

// SessionInfo is a sign-in the server keeps a record of. The browser's
// cookie or the command line's token holds the session itself, sealed; it
// works only while its record exists, so deleting the record revokes it on
// every replica at once. The ID isn't a credential.
type SessionInfo struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	// Via is how they signed in: oidc, cli or local.
	Via       string    `json:"via"`
	IP        string    `json:"ip,omitempty"`
	UserAgent string    `json:"userAgent,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Current marks the session of the request that asks.
	Current bool `json:"current,omitempty"`
}

// maxUserAgent is how much of a client's User-Agent a record keeps.
const maxUserAgent = 200

// storeTimeout bounds the lookups that requests and sign-ins wait for.
const storeTimeout = 10 * time.Second

// newSessionID makes a session's ID. It starts with the key's: sessions
// sealed with an earlier key can't be used, so they aren't listed.
func (a *authenticator) newSessionID() string { return a.sealer.keyID + randomString(16) }

// recordSession stores the record that makes a new session work.
func (a *authenticator) recordSession(r *http.Request, ip string, s *session) error {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	ua := []rune(noNUL(r.UserAgent()))
	if len(ua) > maxUserAgent {
		ua = ua[:maxUserAgent]
	}
	return a.store.createSession(ctx, SessionInfo{ID: s.ID, Username: s.User.Username, Via: s.User.Via, IP: ip, UserAgent: string(ua),
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond), ExpiresAt: time.Unix(s.Expires, 0).UTC()})
}

// live reports whether a session can be used: not expired and not revoked.
func (a *authenticator) live(ctx context.Context, s *session) (bool, error) {
	if s.ID == "" || time.Now().Unix() > s.Expires {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return a.store.hasSession(ctx, s.ID)
}

// listSessions lists the caller's sessions; with all=true (server admins),
// everyone's.
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, ri *reqInfo) {
	username := ri.user.Username
	if r.URL.Query().Get("all") == "true" {
		if !atLeast(serverRole(ri.grants), config.RoleAdmin) {
			s.deny(r, "auth.sessions", "", "needs admin")
			writeError(w, http.StatusForbidden, "you need the admin role to see everyone's sessions")
			return
		}
		username = ""
	}
	list, err := s.store.listSessions(r.Context(), username)
	if err != nil {
		s.log.Error("listing sessions", "error", err)
		writeError(w, http.StatusServiceUnavailable, "reading the sessions failed; try again")
		return
	}
	out := []SessionInfo{}
	for _, sess := range list {
		if strings.HasPrefix(sess.ID, s.auth.sealer.keyID) {
			sess.Current = ri.session != nil && sess.ID == ri.session.ID
			out = append(out, sess)
		}
	}
	writeJSONResponse(w, http.StatusOK, out)
}

// revokeSession ends one of the caller's sessions; server admins end
// anyone's. Someone else's session answers like one that doesn't exist.
func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request, ri *reqInfo) {
	id := r.PathValue("id")
	if !urlSafe(id) || len(id) > 64 {
		writeError(w, http.StatusNotFound, "no such session")
		return
	}
	sess, err := s.store.getSession(r.Context(), id)
	if err == nil && sess.Username != ri.user.Username && !atLeast(serverRole(ri.grants), config.RoleAdmin) {
		s.deny(r, "auth.revoke", "", "someone else's session")
		err = errNotFound
	}
	if err == nil {
		err = s.store.deleteSession(r.Context(), id)
	}
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "no such session")
		return
	case err != nil:
		s.log.Error("revoking a session", "error", err)
		writeError(w, http.StatusServiceUnavailable, "revoking the session failed; try again")
		return
	}
	s.event(r, "auth.revoke", "ok", "", sess.Username, sess.Via+" session "+id)
	if ri.session != nil && ri.session.ID == id && !ri.session.bearer {
		s.auth.clearSession(w)
	}
	writeJSONResponse(w, http.StatusOK, map[string]string{"status": "revoked"})
}

// pruneSessions deletes the records of expired sessions.
func (s *Server) pruneSessions() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := s.store.pruneSessions(ctx); err != nil {
		s.log.Warn("pruning sessions", "error", err)
	}
}
