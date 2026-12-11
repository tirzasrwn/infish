package ui

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"infish/internal/infisical"
)

//go:embed browse.html
var browseHTML string

// browser is the read-only slice of *infisical.Client the page uses. Tests
// replace it with a fake.
type browser interface {
	Projects(ctx context.Context) ([]infisical.Project, error)
	Environments(ctx context.Context, project string) ([]infisical.Environment, error)
	Folders(ctx context.Context, project, env, path string) ([]infisical.Folder, error)
	Secrets(ctx context.Context, project, env, path string, opts infisical.SecretOptions) ([]infisical.Secret, error)
}

type browsePage struct {
	Service   string
	Services  []string
	Projects  []infisical.Project
	Project   string
	Envs      []infisical.Environment
	Env       string
	Path      string
	Folders   []infisical.Folder
	Secrets   []infisical.Secret
	Masked    map[string]bool
	ShowValue bool
	Err       string
}

func (s *server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	p := browsePage{
		Service:   strings.TrimSpace(q.Get("service")),
		Project:   strings.TrimSpace(q.Get("project")),
		Env:       strings.TrimSpace(q.Get("env")),
		Path:      strings.TrimSpace(q.Get("path")),
		Masked:    map[string]bool{},
		ShowValue: q.Get("values") != "0",
	}

	names, err := s.st.List()
	if err != nil {
		p.Err = err.Error()
		s.renderBrowse(w, p)
		return
	}
	p.Services = names
	if p.Service == "" {
		s.renderBrowse(w, p)
		return
	}

	cfg, err := s.st.ReadConfig(p.Service)
	if err != nil {
		s.browseError(w, p, err)
		return
	}
	for _, k := range cfg.MaskedKeys {
		p.Masked[k] = true
	}
	// The bound target fills whatever the query did not name explicitly.
	// Trimmed values are the ones the page actually uses, so whitespace-only
	// params must not suppress the default.
	if cfg.Bound() {
		if p.Project == "" {
			p.Project = cfg.Project
		}
		if p.Env == "" {
			p.Env = cfg.Environment
		}
		if p.Path == "" {
			p.Path = cfg.PathOrRoot()
		}
	}
	if p.Path == "" {
		p.Path = "/"
	}

	ctx := r.Context()
	b, err := s.openService(p.Service)
	if err != nil {
		s.browseError(w, p, err)
		return
	}
	if p.Projects, err = b.Projects(ctx); err != nil {
		s.browseError(w, p, err)
		return
	}
	if p.Project == "" {
		s.renderBrowse(w, p)
		return
	}
	if p.Envs, err = b.Environments(ctx, p.Project); err != nil {
		s.browseError(w, p, err)
		return
	}
	if p.Env == "" {
		s.renderBrowse(w, p)
		return
	}
	if p.Folders, err = b.Folders(ctx, p.Project, p.Env, p.Path); err != nil {
		s.browseError(w, p, err)
		return
	}
	if p.Secrets, err = b.Secrets(ctx, p.Project, p.Env, p.Path, infisical.SecretOptions{Values: true}); err != nil {
		s.browseError(w, p, err)
		return
	}
	s.renderBrowse(w, p)
}

// browseError keeps the service list visible so the user can switch instead of
// being stuck on a broken service.
func (s *server) browseError(w http.ResponseWriter, p browsePage, err error) {
	p.Err = p.Service + ": " + err.Error()
	p.Service, p.Projects, p.Envs, p.Folders, p.Secrets = "", nil, nil, nil, nil
	s.renderBrowse(w, p)
}

// openService reads a stored cURL and opens a read-only client for it.
func (s *server) openService(name string) (browser, error) {
	text, err := s.st.Read(name)
	if err != nil {
		return nil, fmt.Errorf("stored curl %q: %w", name, err)
	}
	return s.open(text)
}

func (s *server) renderBrowse(w http.ResponseWriter, p browsePage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	tpl := template.Must(template.New("browse").Parse(browseHTML))
	_ = tpl.Execute(w, p)
}
