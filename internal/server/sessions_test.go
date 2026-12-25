package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/hayone1/gitopsify/pkg/config"
)

var (
	platformAdmin = map[string]any{"sub": "9", "email": "root@acme.io", "email_verified": true, "groups": []string{"platform"}}
	viewerBob     = map[string]any{"sub": "2", "email": "bob@acme.io", "email_verified": true}
)

func sessionsOf(t *testing.T, c *client, path string) []SessionInfo {
	t.Helper()
	var list []SessionInfo
	if status := c.get(path, &list); status != http.StatusOK {
		t.Fatalf("GET %s: %d", path, status)
	}
	return list
}

func current(t *testing.T, c *client) SessionInfo {
	t.Helper()
	for _, s := range sessionsOf(t, c, "/api/v1/auth/sessions") {
		if s.Current {
			return s
		}
	}
	t.Fatal("no current session")
	return SessionInfo{}
}

func TestSessionStores(t *testing.T) {
	ctx := context.Background()
	for name, st := range testStores(t) {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Microsecond)
			a := SessionInfo{ID: "a", Username: "ada@acme.io", Via: "oidc", IP: "10.0.0.1", UserAgent: "Firefox/1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}
			b := SessionInfo{ID: "b", Username: "ada@acme.io", Via: "cli", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
			c := SessionInfo{ID: "c", Username: "bob@acme.io", Via: "oidc", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
			old := SessionInfo{ID: "old", Username: "ada@acme.io", Via: "oidc", CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
			for _, s := range []SessionInfo{a, b, c, old} {
				if err := st.createSession(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := st.getSession(ctx, "a"); err != nil || *got != a {
				t.Errorf("get: %+v %v, want %+v", got, err, a)
			}
			for id, want := range map[string]bool{"a": true, "old": false, "nope": false} {
				if ok, err := st.hasSession(ctx, id); ok != want || err != nil {
					t.Errorf("has %s: %v %v", id, ok, err)
				}
			}
			ids := func(user string) string {
				list, err := st.listSessions(ctx, user)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, s := range list {
					out = append(out, s.ID)
				}
				return strings.Join(out, " ")
			}
			if got := ids("ada@acme.io"); got != "b a" {
				t.Errorf("ada's: %q", got)
			}
			if got := ids(""); got != "b a c" {
				t.Errorf("everyone's: %q", got)
			}
			if err := st.pruneSessions(ctx); err != nil {
				t.Error(err)
			}
			if err := st.deleteSession(ctx, "old"); !errors.Is(err, errNotFound) {
				t.Errorf("the expired session wasn't pruned: %v", err)
			}
			if err := st.deleteSession(ctx, "a"); err != nil {
				t.Error(err)
			}
			if ok, _ := st.hasSession(ctx, "a"); ok {
				t.Error("a deleted session is still there")
			}
			if err := st.deleteSession(ctx, "a"); !errors.Is(err, errNotFound) {
				t.Errorf("deleting twice: %v", err)
			}
		})
	}
}

func TestFileSessionsPersist(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	st, err := newFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.createSession(ctx, SessionInfo{ID: "a", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "sessions.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("sessions.json: %v %v", fi, err)
	}
	again, err := newFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := again.hasSession(ctx, "a"); !ok {
		t.Error("a restart lost the session")
	}
	// A damaged file signs everyone out instead of stopping the server.
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err = newFileStore(dir); err != nil {
		t.Fatal(err)
	}
	if ok, _ := again.hasSession(ctx, "a"); ok {
		t.Error("a session from a damaged file")
	}
}

func TestRevokeSession(t *testing.T) {
	e := newTestEnv(t, nil)
	laptop, desktop, bob, root := e.login(ada), e.login(ada), e.login(viewerBob), e.login(platformAdmin)
	if list := sessionsOf(t, desktop, "/api/v1/auth/sessions"); len(list) != 2 {
		t.Fatalf("ada's sessions: %+v", list)
	}
	lost, bobs := current(t, laptop), current(t, bob)
	if lost.Username != "ada@acme.io" || lost.Via != "oidc" || lost.IP == "" || lost.UserAgent == "" || !lost.ExpiresAt.After(lost.CreatedAt) {
		t.Errorf("record: %+v", lost)
	}

	// Others can't see or revoke it; it looks like it doesn't exist.
	if status := bob.get("/api/v1/auth/sessions?all=true", nil); status != http.StatusForbidden {
		t.Errorf("a viewer listing everyone's: %d", status)
	}
	if status := bob.do(http.MethodDelete, "/api/v1/auth/sessions/"+lost.ID, nil, nil); status != http.StatusNotFound {
		t.Errorf("revoking someone else's: %d", status)
	}
	// Nor can another site: it needs the CSRF header.
	if status := desktop.do(http.MethodDelete, "/api/v1/auth/sessions/"+lost.ID, nil, nil, csrfHeader, ""); status != http.StatusForbidden {
		t.Errorf("without the CSRF header: %d", status)
	}
	if status := laptop.get("/api/v1/me", nil); status != http.StatusOK {
		t.Fatalf("the session ended early: %d", status)
	}

	// Its owner revokes it from another browser, and only that one ends.
	if status := desktop.do(http.MethodDelete, "/api/v1/auth/sessions/"+lost.ID, nil, nil); status != http.StatusOK {
		t.Fatalf("revoke: %d", status)
	}
	if status := laptop.get("/api/v1/me", nil); status != http.StatusUnauthorized {
		t.Errorf("the revoked session: %d", status)
	}
	if status := desktop.get("/api/v1/me", nil); status != http.StatusOK {
		t.Errorf("the other session: %d", status)
	}
	for _, id := range []string{lost.ID, "nope", "%ff", "%00", strings.Repeat("a", 100)} {
		if status := desktop.do(http.MethodDelete, "/api/v1/auth/sessions/"+id, nil, nil); status != http.StatusNotFound {
			t.Errorf("revoking %.10q: %d", id, status)
		}
	}

	// Admins without limits revoke anyone's.
	if list := sessionsOf(t, root, "/api/v1/auth/sessions?all=true"); len(list) != 3 {
		t.Errorf("everyone's: %+v", list)
	}
	if status := root.do(http.MethodDelete, "/api/v1/auth/sessions/"+bobs.ID, nil, nil); status != http.StatusOK {
		t.Errorf("an admin revoking: %d", status)
	}
	if status := bob.get("/api/v1/me", nil); status != http.StatusUnauthorized {
		t.Errorf("bob after an admin revoked: %d", status)
	}
	evs, _ := e.s.audit.query(auditQuery{Action: "auth.revoke"})
	if len(evs) != 2 || evs[0].Actor != "root@acme.io" || evs[0].Target != "bob@acme.io" {
		t.Errorf("audit: %+v", evs)
	}
}

// An admin of some clusters only isn't an admin of the server's sessions.
func TestScopedAdminSessions(t *testing.T) {
	e := newTestEnv(t, func(c *config.Server) {
		c.Spec.RBAC.Bindings = []config.ServerBinding{{Role: "admin", Groups: []string{"shop"}, Clusters: []string{"dev"}}}
	})
	bob, scoped := e.login(viewerBob), e.login(ada)
	if status := scoped.get("/api/v1/auth/sessions?all=true", nil); status != http.StatusForbidden {
		t.Errorf("listing: %d", status)
	}
	if status := scoped.do(http.MethodDelete, "/api/v1/auth/sessions/"+current(t, bob).ID, nil, nil); status != http.StatusNotFound {
		t.Errorf("revoking: %d", status)
	}
}

// Signing out ends the session itself, not only this browser's copy.
func TestLogoutRevokes(t *testing.T) {
	e := newTestEnv(t, nil)
	c := e.login(ada)
	var stolen string
	for _, ck := range c.http.Jar.Cookies(mustURL(e.srv.URL)) {
		if ck.Name == sessionCookie {
			stolen = ck.Value
		}
	}
	with := []string{"Cookie", sessionCookie + "=" + stolen}
	if status := e.anonymous().do(http.MethodGet, "/api/v1/me", nil, nil, with...); status != http.StatusOK {
		t.Fatalf("the copied cookie: %d", status)
	}
	if status := c.do(http.MethodPost, "/api/v1/auth/logout", nil, nil); status != http.StatusOK {
		t.Fatalf("logout: %d", status)
	}
	if status := e.anonymous().do(http.MethodGet, "/api/v1/me", nil, nil, with...); status != http.StatusUnauthorized {
		t.Errorf("the copied cookie after signing out: %d", status)
	}

	// The command line's too.
	verifier := oauth2.GenerateVerifier()
	code, _, _ := cliSignIn(t, e, ada, oauth2.S256ChallengeFromVerifier(verifier), "x", false)
	_, out := exchange(t, e, code, verifier)
	auth := []string{"Authorization", "Bearer " + out["token"].(string)}
	cli := e.anonymous()
	if status := cli.do(http.MethodPost, "/api/v1/auth/logout", nil, nil, auth...); status != http.StatusOK {
		t.Errorf("command-line logout: %d", status)
	}
	if status := cli.do(http.MethodGet, "/api/v1/me", nil, nil, auth...); status != http.StatusUnauthorized {
		t.Errorf("the token after signing out: %d", status)
	}
}

// brokenSessions is a store that can't answer about sessions.
type brokenSessions struct{ store }

var errStore = errors.New("postgres://user:pw@db is down")

func (brokenSessions) hasSession(context.Context, string) (bool, error) { return false, errStore }
func (brokenSessions) createSession(context.Context, SessionInfo) error { return errStore }
func (brokenSessions) listSessions(context.Context, string) ([]SessionInfo, error) {
	return nil, errStore
}
func (brokenSessions) deleteSession(context.Context, string) error { return errStore }

// A store that is down isn't a sign-out, and never lets anyone in.
func TestSessionStoreDown(t *testing.T) {
	e := newTestEnv(t, nil)
	c := e.login(ada)
	good := e.s.auth.store
	e.s.auth.store = brokenSessions{good}
	defer func() { e.s.auth.store = good }()
	var out map[string]string
	if status := c.get("/api/v1/me", &out); status != http.StatusServiceUnavailable || strings.Contains(out["error"], "pw") {
		t.Errorf("me: %d %v", status, out)
	}
	// Signing out still makes this browser forget the session.
	if status := c.do(http.MethodPost, "/api/v1/auth/logout", nil, nil, csrfHeader, ""); status != http.StatusServiceUnavailable || len(c.http.Jar.Cookies(mustURL(e.srv.URL))) == 0 {
		t.Errorf("another site signed the browser out: %d", status)
	}
	if status := c.do(http.MethodPost, "/api/v1/auth/logout", nil, &out); status != http.StatusServiceUnavailable || out["error"] != notRevoked {
		t.Errorf("signing out: %d %v", status, out)
	}
	if left := c.http.Jar.Cookies(mustURL(e.srv.URL)); len(left) != 0 {
		t.Errorf("cookies after signing out: %v", left)
	}
	other := e.anonymous()
	resp, err := other.http.Get(e.srv.URL + "/api/v1/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || len(other.http.Jar.Cookies(mustURL(e.srv.URL))) != 0 {
		t.Errorf("signing in: %d, cookies %v", resp.StatusCode, other.http.Jar.Cookies(mustURL(e.srv.URL)))
	}
}

// Listing and revoking say to try again when only they fail (a full disk).
func TestSessionRecordsUnavailable(t *testing.T) {
	e := newTestEnv(t, nil)
	c := e.login(ada)
	var mine []SessionInfo
	if status := c.get("/api/v1/auth/sessions", &mine); status != http.StatusOK || len(mine) != 1 {
		t.Fatalf("sessions: %d %v", status, mine)
	}
	good := e.s.store
	e.s.store = brokenSessions{good}
	defer func() { e.s.store = good }()
	var out map[string]string
	if status := c.get("/api/v1/auth/sessions", &out); status != http.StatusServiceUnavailable || strings.Contains(out["error"], "pw") {
		t.Errorf("listing: %d %v", status, out)
	}
	if status := c.do(http.MethodDelete, "/api/v1/auth/sessions/"+mine[0].ID, nil, &out); status != http.StatusServiceUnavailable || strings.Contains(out["error"], "pw") {
		t.Errorf("revoking: %d %v", status, out)
	}
	if status := c.get("/api/v1/me", nil); status != http.StatusOK {
		t.Errorf("the session after a failed revocation: %d", status)
	}
}

// A live log ends soon after its session is revoked.
func TestRevokedStreamEnds(t *testing.T) {
	old := streamHeartbeat
	streamHeartbeat = 20 * time.Millisecond
	defer func() { streamHeartbeat = old }()
	e := newTestEnv(t, nil)
	c := e.login(ada)
	block := make(chan struct{})
	run, err := e.s.runs.start(context.Background(), Run{Type: RunScan, Cluster: "dev", CreatedBy: "ada@acme.io"}, func(ctx context.Context, _ *runContext) error {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(block)
	resp, err := c.http.Get(e.srv.URL + "/api/v1/runs/" + run.ID + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	ended := make(chan struct{})
	alive := make(chan struct{}, 1)
	go func() {
		defer close(ended)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), ": keep-alive") {
				select {
				case alive <- struct{}{}:
				default:
				}
			}
		}
	}()
	select {
	case <-alive:
	case <-ended:
		t.Fatal("the stream ended by itself")
	case <-time.After(5 * time.Second):
		t.Fatal("no keep-alive")
	}
	if err := e.s.store.deleteSession(context.Background(), current(t, c).ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the stream outlived its session")
	}
}

func TestSignInPath(t *testing.T) {
	for p, want := range map[string]bool{"/api/v1/auth/login": true, "/api/v1/auth/token": true, "/api/v1/auth/sessionsx": true,
		"/api/v1/auth/callback": true, "/api/v1/auth/local": true, "/api/v1/auth/cli": false, "/api/v1/auth/logout": false,
		"/api/v1/auth/sessions": false, "/api/v1/auth/sessions/abc": false, "/api/v1/runs": false} {
		if got := signInPath(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

// Routes anyone can call don't read large bodies.
func TestPublicBodiesAreSmall(t *testing.T) {
	e := newTestEnv(t, nil)
	pad := strings.Repeat(" ", 100<<10)
	for path, body := range map[string]string{"/api/v1/auth/cli": `{"confirm":true}`, "/api/v1/auth/token": `{"code":"x","verifier":"y"}`} {
		for _, large := range []bool{false, true} {
			b := body
			if large {
				b = pad + body
			}
			resp, err := e.anonymous().http.Post(e.srv.URL+path, "application/json", strings.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			msg, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if got := strings.Contains(string(msg), "too large"); got != large {
				t.Errorf("%s, large %v: %d %s", path, large, resp.StatusCode, msg)
			}
		}
	}
}

// Sessions sealed with another key are dead, and not listed as active.
func TestRotatedKeySessions(t *testing.T) {
	e := newTestEnv(t, nil)
	before := e.login(ada)
	sl, err := newSealer([]byte("another key, 32 bytes or longer..."))
	if err != nil {
		t.Fatal(err)
	}
	e.s.auth.sealer = sl
	if status := before.get("/api/v1/me", nil); status != http.StatusUnauthorized {
		t.Errorf("a session of the old key: %d", status)
	}
	if list := sessionsOf(t, e.login(ada), "/api/v1/auth/sessions"); len(list) != 1 || !list[0].Current {
		t.Errorf("sessions: %+v", list)
	}
}

// A local sign-in the store refused can be tried again with the same link.
func TestLocalTokenRestored(t *testing.T) {
	a := &authenticator{local: "once"}
	if !a.useLocalToken("once") || a.useLocalToken("once") {
		t.Fatal("the link works once")
	}
	a.restoreLocalToken("once")
	if !a.useLocalToken("once") {
		t.Error("the link is dead after a failed sign-in")
	}
}
