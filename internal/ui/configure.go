package ui

import (
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"infish/internal/infisical"
	"infish/internal/store"
)

//go:embed configure.html
var configureHTML string

type configurePage struct {
	Service  string
	Services []string
	Projects []infisical.Project
	Project  string
	Envs     []infisical.Environment
	Env      string
	Path     string
	Parent   string
	Folders  []infisical.Folder
	Secrets  []infisical.Secret
	Masked   map[string]bool
	Err      string
}

func (s *server) handleConfigure(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.configureGet(w, r)
	case http.MethodPost:
		s.configurePost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *server) configureGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := configurePage{
		Service: strings.TrimSpace(q.Get("service")),
		Project: strings.TrimSpace(q.Get("project")),
		Env:     strings.TrimSpace(q.Get("env")),
		Path:    strings.TrimSpace(q.Get("path")),
		Masked:  map[string]bool{},
	}
	names, err := s.st.List()
	if err != nil {
		p.Err = err.Error()
		s.renderConfigure(w, p)
		return
	}
	p.Services = names
	if p.Service == "" {
		s.renderConfigure(w, p)
		return
	}

	cfg, err := s.st.ReadConfig(p.Service)
	if err != nil {
		s.configureError(w, p, err)
		return
	}
	for _, k := range cfg.MaskedKeys {
		p.Masked[k] = true
	}
	// The bound target fills whatever the query did not name explicitly.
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

	ctx := r.Context()
	b, err := s.openService(p.Service)
	if err != nil {
		s.configureError(w, p, err)
		return
	}
	if p.Projects, err = b.Projects(ctx); err != nil {
		s.configureError(w, p, err)
		return
	}
	if p.Project == "" {
		s.renderConfigure(w, p)
		return
	}
	if p.Envs, err = b.Environments(ctx, p.Project); err != nil {
		s.configureError(w, p, err)
		return
	}
	if p.Env == "" {
		s.renderConfigure(w, p)
		return
	}
	if p.Path == "" {
		p.Path = "/"
	}
	p.Parent = parentPath(p.Path)
	if p.Folders, err = b.Folders(ctx, p.Project, p.Env, p.Path); err != nil {
		s.configureError(w, p, err)
		return
	}
	if p.Secrets, err = b.Secrets(ctx, p.Project, p.Env, p.Path, infisical.SecretOptions{}); err != nil {
		s.configureError(w, p, err)
		return
	}
	s.renderConfigure(w, p)
}

// parentPath returns the folder one level above p, never above "/".
func parentPath(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "/"
}

func (s *server) configurePost(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("service"))
	status, err := func() (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.PostFormValue("clear") != "" {
			if err := s.st.DeleteConfig(name); err != nil {
				if errors.Is(err, store.ErrName) {
					return http.StatusBadRequest, err
				}
				return http.StatusInternalServerError, err
			}
			return http.StatusSeeOther, nil
		}
		if _, err := s.st.Read(name); err != nil {
			return http.StatusBadRequest, fmt.Errorf("no stored curl for %q: %w", name, err)
		}
		cfg := store.Config{
			Project:     strings.TrimSpace(r.PostFormValue("project")),
			Environment: strings.TrimSpace(r.PostFormValue("environment")),
			Path:        strings.TrimSpace(r.PostFormValue("path")),
			MaskedKeys:  r.PostForm["masked"],
		}
		if cfg.Project == "" || cfg.Environment == "" {
			return http.StatusBadRequest, errors.New("project and environment are required")
		}
		if cfg.Path != "" && !strings.HasPrefix(cfg.Path, "/") {
			cfg.Path = "/" + cfg.Path
		}
		if err := s.st.WriteConfig(name, cfg); err != nil {
			if errors.Is(err, store.ErrName) {
				return http.StatusBadRequest, err
			}
			return http.StatusInternalServerError, err
		}
		return http.StatusSeeOther, nil
	}()
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// configureError keeps the service list and name visible instead of trapping
// the user on a service whose cURL cannot be opened.
func (s *server) configureError(w http.ResponseWriter, p configurePage, err error) {
	p.Err = p.Service + ": " + err.Error()
	p.Project, p.Projects, p.Envs, p.Folders, p.Secrets = "", nil, nil, nil, nil
	s.renderConfigure(w, p)
}

// configureHref builds a configure URL for the given target, escaping values.
func configureHref(service, project, env, path string) string {
	parts := []string{"service=" + url.QueryEscape(service)}
	if project != "" {
		parts = append(parts, "project="+url.QueryEscape(project))
	}
	if env != "" {
		parts = append(parts, "env="+url.QueryEscape(env))
	}
	if path != "" {
		parts = append(parts, "path="+url.QueryEscape(path))
	}
	return "/configure?" + strings.Join(parts, "&")
}

func (s *server) renderConfigure(w http.ResponseWriter, p configurePage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	tpl := template.Must(template.New("configure").Funcs(template.FuncMap{
		"href": configureHref,
	}).Parse(configureHTML))
	_ = tpl.Execute(w, p)
}
