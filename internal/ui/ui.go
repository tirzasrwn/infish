// Package ui serves a loopback-only editor for stored cURLs and their targets.
package ui

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"infish/internal/infisical"
	"infish/internal/store"
)

//go:embed index.html
var indexHTML string

//go:embed edit.html
var editHTML string

const cookieName = "infish_ui"

type Options struct {
	Addr   string
	NoOpen bool
	Dir    string
}

// Serve runs the editor on a loopback address until the process is stopped.
func Serve(o Options) error {
	addr, err := normalizeAddr(o.Addr)
	if err != nil {
		return err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(b[:])

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		ln.Close()
		return fmt.Errorf("refusing to serve on non-loopback address %s", ln.Addr())
	}

	url := "http://" + ln.Addr().String() + "/?t=" + token
	fmt.Fprintln(os.Stdout, url)
	if !o.NoOpen {
		go func() {
			if err := openBrowser(url); err != nil {
				fmt.Fprintln(os.Stderr, "open browser:", err)
			}
		}()
	}
	return http.Serve(ln, NewHandler(o.Dir, token))
}

// normalizeAddr accepts only host:port values whose host is loopback.
func normalizeAddr(addr string) (string, error) {
	if addr == "" {
		return "127.0.0.1:0", nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid --addr %q: use loopback host:port", addr)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 0 || p > 65535 {
		return "", fmt.Errorf("invalid port in --addr %q", addr)
	}
	if strings.EqualFold(host, "localhost") {
		ips, err := net.LookupHost(host)
		if err != nil {
			return "", fmt.Errorf("resolve localhost: %w", err)
		}
		if len(ips) == 0 {
			return "", errors.New("localhost did not resolve")
		}
		for _, s := range ips {
			ip := net.ParseIP(s)
			if ip == nil || !ip.IsLoopback() {
				return "", fmt.Errorf("localhost resolves to non-loopback %s", s)
			}
		}
		return net.JoinHostPort(ips[0], port), nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", fmt.Errorf("--addr host %q is not an IP address or localhost", host)
	}
	if !ip.IsLoopback() {
		return "", fmt.Errorf("--addr %q is not loopback; the editor refuses non-local access", addr)
	}
	return net.JoinHostPort(host, port), nil
}

func openBrowser(url string) error {
	path, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open not found")
	}
	cmd := exec.Command(path, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// NewHandler returns the authenticated editor handler for the store at dir.
// The token is the per-run secret printed in the URL.
func NewHandler(dir, token string) http.Handler {
	return newHandler(dir, token, nil)
}

// newHandler allows tests to inject the cURL to client constructor.
func newHandler(dir, token string, open func(curl string) (browser, error)) http.Handler {
	if token == "" {
		panic("ui: empty token")
	}
	if open == nil {
		open = func(curl string) (browser, error) { return infisical.New(curl) }
	}
	s := &server{
		st:    store.New(dir),
		token: token,
		open:  open,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleList)
	mux.HandleFunc("/service", s.handleService)
	mux.HandleFunc("/edit", s.handleEdit)
	mux.HandleFunc("/save", s.handleSave)
	mux.HandleFunc("/delete", s.handleDelete)
	// Old URLs from the split browse/configure pages.
	mux.HandleFunc("/browse", s.redirectLegacy)
	mux.HandleFunc("/configure", s.redirectLegacy)
	return s.requireToken(mux)
}

type server struct {
	st    *store.Store
	token string
	open  func(curl string) (browser, error)
	// mu serialises the existence check and write in save and delete.
	mu sync.Mutex
}

// requireToken accepts the per-run token in the query (setting a cookie) or the
// cookie it set earlier. Mutations must be same-origin form posts.
func (s *server) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			if !sameOrigin(r) {
				http.Error(w, fmt.Sprintf("forbidden: Origin %q does not match Host %q; open the printed URL unchanged or set a proxy that preserves Host", r.Header.Get("Origin"), r.Host), http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
				return
			}
		}
		if t := r.URL.Query().Get("t"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
			http.SetCookie(w, &http.Cookie{
				Name:     cookieName,
				Value:    s.token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(cookieName); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if originHost(origin) == r.Host {
		return true
	}
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" && originHost(origin) == fwd {
		return true
	}
	return false
}

func originHost(origin string) string {
	if i := strings.Index(origin, "://"); i >= 0 {
		origin = origin[i+3:]
	}
	if i := strings.IndexAny(origin, "/?#"); i >= 0 {
		origin = origin[:i]
	}
	return origin
}

func renderPage(w http.ResponseWriter, tpl *template.Template, v any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_ = tpl.Execute(w, v)
}

type row struct {
	Name    string
	Bound   bool
	Target  string
	Masked  int
	Updated string
}

type indexPage struct {
	Rows     []row
	GitWarn  bool
	GitEntry string
}

func (s *server) handleList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	names, err := s.st.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	p := indexPage{}
	p.GitWarn, p.GitEntry = gitIgnoreWarning(s.st.Dir)
	for _, name := range names {
		cfg, err := s.st.ReadConfig(name)
		if err != nil {
			// A corrupt config must not hide a service that still has a cURL.
			cfg = store.Config{}
		}
		row := row{
			Name:    name,
			Bound:   cfg.Bound(),
			Target:  cfg.Project + " / " + cfg.Environment + " / " + cfg.PathOrRoot(),
			Masked:  len(cfg.MaskedKeys),
			Updated: modTime(s.st.Path(name)),
		}
		p.Rows = append(p.Rows, row)
	}
	renderPage(w, template.Must(template.New("index").Parse(indexHTML)), p)
}

func modTime(path string) string {
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime().Format("2006-01-02 15:04")
	}
	return ""
}

type editPage struct {
	Name      string
	Curl      string
	CloneFrom string
}

func (s *server) handleEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	p := editPage{Name: strings.TrimSpace(q.Get("name"))}
	if p.Name != "" {
		text, err := s.st.Read(p.Name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		p.Curl = text
		if q.Get("clone") != "" {
			p.CloneFrom = p.Name
			p.Name = s.freeName(p.Name)
		}
	}
	renderPage(w, template.Must(template.New("edit").Parse(editHTML)), p)
}

// freeName suggests a new service name based on base, suffixing -copy, -copy2,
// ... when the name is taken.
func (s *server) freeName(base string) string {
	names, _ := s.st.List()
	taken := map[string]bool{}
	for _, n := range names {
		taken[n] = true
	}
	candidate := base + "-copy"
	for i := 2; taken[candidate]; i++ {
		candidate = base + "-copy" + strconv.Itoa(i)
	}
	return candidate
}

func (s *server) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	original := strings.TrimSpace(r.PostFormValue("original"))
	text := r.PostFormValue("curl")

	status, err := func() (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if name != original {
			_, err := s.st.Read(name)
			switch {
			case err == nil:
				return http.StatusConflict, fmt.Errorf("%q already exists; edit that service or delete it first", name)
			case errors.Is(err, store.ErrName):
				return http.StatusBadRequest, err
			case !errors.Is(err, os.ErrNotExist):
				return http.StatusInternalServerError, err
			}
		}
		cfg := store.Config{}
		haveCfg := false
		source := original
		if source == "" {
			source = strings.TrimSpace(r.PostFormValue("clone_from"))
		}
		if source != "" {
			c, err := s.st.ReadConfig(source)
			if err == nil && c.Bound() || len(c.MaskedKeys) > 0 {
				cfg, haveCfg = c, true
			}
		}
		if err := s.st.Write(name, text); err != nil {
			if errors.Is(err, store.ErrName) || strings.TrimSpace(text) == "" {
				return http.StatusBadRequest, err
			}
			return http.StatusInternalServerError, err
		}
		if haveCfg {
			if err := s.st.WriteConfig(name, cfg); err != nil {
				return http.StatusInternalServerError, err
			}
		}
		if name != original && original != "" {
			if err := s.st.Delete(original); err != nil && !errors.Is(err, os.ErrNotExist) {
				return http.StatusInternalServerError, fmt.Errorf("wrote %q but could not remove old %q: %w", name, original, err)
			}
			if err := s.st.DeleteConfig(original); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("wrote %q but could not move its target: %w", name, err)
			}
		}
		return http.StatusSeeOther, nil
	}()
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, "/service?name="+name, http.StatusSeeOther)
}

func (s *server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	status, err := func() (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		// Delete the config first: it is a no-op when absent, so a failure here
		// leaves the service intact. An orphan config is still removable.
		if err := s.st.DeleteConfig(name); err != nil {
			if errors.Is(err, store.ErrName) {
				return http.StatusBadRequest, err
			}
			return http.StatusInternalServerError, err
		}
		if err := s.st.Delete(name); err != nil {
			switch {
			case errors.Is(err, store.ErrName):
				return http.StatusBadRequest, err
			case errors.Is(err, os.ErrNotExist):
				return http.StatusNotFound, err
			default:
				return http.StatusInternalServerError, err
			}
		}
		return http.StatusSeeOther, nil
	}()
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// redirectLegacy sends the old split pages to the unified service page.
func (s *server) redirectLegacy(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("name")
	if name == "" {
		name = q.Get("service")
	}
	if name == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	q.Del("service")
	q.Set("name", name)
	http.Redirect(w, r, "/service?"+q.Encode(), http.StatusSeeOther)
}

// gitIgnoreWarning reports the repo-relative entry expected in the top-level
// .gitignore when the store directory is not covered by it.
func gitIgnoreWarning(dir string) (bool, string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false, ""
	}
	top := ""
	for p := abs; ; p = filepath.Dir(p) {
		if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
			top = p
			break
		}
		if parent := filepath.Dir(p); parent == p {
			return false, ""
		}
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil || rel == "." {
		return false, ""
	}
	entry := filepath.ToSlash(rel) + "/"
	b, err := os.ReadFile(filepath.Join(top, ".gitignore"))
	if err != nil {
		return true, entry
	}
	// An ignored ancestor (e.g. "curls/" covering "curls/infish/") is enough.
	for p := rel; ; p = filepath.Dir(p) {
		cand := filepath.ToSlash(p) + "/"
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == cand || line == "/"+cand {
				return false, ""
			}
		}
		if parent := filepath.Dir(p); parent == p {
			break
		}
	}
	return true, entry
}
