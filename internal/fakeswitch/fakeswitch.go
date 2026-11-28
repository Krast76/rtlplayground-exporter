// Package fakeswitch is an in-memory RTLPlayground switch for tests. It serves
// JSON fixtures recorded from a real device and mimics its authentication:
// POST /login answers 302 with a session cookie, unauthenticated API calls
// answer 401.
package fakeswitch

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// Server is a fake switch.
type Server struct {
	*httptest.Server

	Password string
	Dir      string // fixture directory

	mu        sync.Mutex
	sessions  map[string]bool
	overrides map[string][]byte
	n         int

	Logins   atomic.Int64
	Requests atomic.Int64
}

// New starts a fake switch serving fixtures from dir.
func New(dir, password string) *Server {
	s := &Server{Password: password, Dir: dir, sessions: map[string]bool{}, overrides: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// Override replaces the body served for a request URI (path + query).
func (s *Server) Override(uri string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overrides[uri] = body
}

// ExpireSessions forgets all sessions, like a switch reboot or timeout.
func (s *Server) ExpireSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = map[string]bool{}
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.Requests.Add(1)
	w.Header().Set("Connection", "close")
	if r.URL.Path == "/login" && r.Method == http.MethodPost {
		s.Logins.Add(1)
		if r.FormValue("pwd") != s.Password {
			http.Redirect(w, r, "login.html", http.StatusFound)
			return
		}
		s.mu.Lock()
		s.n++
		id := fmt.Sprintf("sess%06d", s.n)
		s.sessions[id] = true
		s.mu.Unlock()
		w.Header().Set("Set-Cookie", "session="+id+"; SameSite=Strict")
		http.Redirect(w, r, "index.html", http.StatusFound)
		return
	}

	ck, err := r.Cookie("session")
	s.mu.Lock()
	ok := err == nil && s.sessions[ck.Value]
	body, overridden := s.overrides[r.URL.RequestURI()]
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "read-only fake", http.StatusMethodNotAllowed)
		return
	}
	if !overridden {
		name := fixtureName(r)
		if name == "" {
			http.NotFound(w, r)
			return
		}
		body, err = os.ReadFile(filepath.Join(s.Dir, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func fixtureName(r *http.Request) string {
	switch r.URL.Path {
	case "/counters.json":
		if r.URL.Query().Get("port") == "1" {
			return "counters_1.json"
		}
		return "counters_2.json"
	case "/vlan.json":
		return "vlan_" + r.URL.Query().Get("vid") + ".json"
	}
	if filepath.Ext(r.URL.Path) != ".json" {
		return ""
	}
	return filepath.Base(r.URL.Path)
}
