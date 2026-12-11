package ui

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"infish/internal/infisical"
	"infish/internal/store"
)

//go:embed service.html
var serviceHTML string

// browser is the read-only slice of *infisical.Client the pages use. Tests
// replace it with a fake.
type browser interface {
	Projects(ctx context.Context) ([]infisical.Project, error)
	Environments(ctx context.Context, project string) ([]infisical.Environment, error)
	Folders(ctx context.Context, project, env, path string) ([]infisical.Folder, error)
	Secrets(ctx context.Context, project, env, path string, opts infisical.SecretOptions) ([]infisical.Secret, error)
}

// openService reads a stored cURL and opens a read-only client for it.
func (s *server) openService(name string) (browser, error) {
	text, err := s.st.Read(name)
	if err != nil {
		return nil, fmt.Errorf("stored curl %q: %w", name, err)
	}
	return s.open(text)
}

// servicePage is the single page that both shows a bound target's secrets and
// lets the human change that target and its masked keys.
type servicePage struct {
	Service     string
	Bound       bool
	Project     string
	Env         string
	Path        string
	Paths       []string
	Projects    []infisical.Project
	Envs        []infisical.Environment
	Folders     []infisical.Folder
	Secrets     []infisical.Secret
	Masked      map[string]bool
	MaskedCount int
	ShowValues  bool
	Query       string
	Filtered    int
	Total       int
	Err         string
}

func (s *server) handleService(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.serviceGet(w, r)
	case http.MethodPost:
		s.servicePost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *server) serviceGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" {
		name = strings.TrimSpace(q.Get("service"))
	}
	p := servicePage{
		Service:    name,
		Project:    strings.TrimSpace(q.Get("project")),
		Env:        strings.TrimSpace(q.Get("env")),
		Path:       strings.TrimSpace(q.Get("path")),
		Masked:     map[string]bool{},
		ShowValues: q.Get("values") != "0",
		Query:      strings.TrimSpace(q.Get("q")),
	}
	if p.Service == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	cfg, err := s.st.ReadConfig(p.Service)
	if err != nil {
		s.serviceError(w, p, err)
		return
	}
	p.Bound = cfg.Bound()
	for _, k := range cfg.MaskedKeys {
		p.Masked[k] = true
	}
	p.MaskedCount = len(cfg.MaskedKeys)
	// The bound target fills the initial view. Picking a different project
	// clears the environment and folder; picking an environment clears the
	// folder, so a stale selection can never be saved silently.
	if p.Project == "" {
		p.Project = cfg.Project
	}
	if p.Env == "" && p.Project == cfg.Project {
		p.Env = cfg.Environment
	}
	if p.Path == "" && p.Project == cfg.Project && p.Env == cfg.Environment {
		p.Path = cfg.PathOrRoot()
	}

	ctx := r.Context()
	b, err := s.openService(p.Service)
	if err != nil {
		s.serviceError(w, p, err)
		return
	}
	if p.Projects, err = b.Projects(ctx); err != nil {
		s.serviceError(w, p, err)
		return
	}
	if p.Project == "" {
		s.renderService(w, p)
		return
	}
	if p.Envs, err = b.Environments(ctx, p.Project); err != nil {
		s.serviceError(w, p, err)
		return
	}
	if p.Env == "" {
		s.renderService(w, p)
		return
	}
	if p.Path == "" {
		p.Path = "/"
	}
	if p.Folders, err = b.Folders(ctx, p.Project, p.Env, p.Path); err != nil {
		s.serviceError(w, p, err)
		return
	}
	p.Paths = pathOptions(p.Path, p.Folders)
	if p.Secrets, err = b.Secrets(ctx, p.Project, p.Env, p.Path, infisical.SecretOptions{Values: p.ShowValues}); err != nil {
		s.serviceError(w, p, err)
		return
	}
	p.Total = len(p.Secrets)
	if p.Query != "" {
		p.Secrets = filterSecrets(p.Secrets, p.Query)
	}
	p.Filtered = len(p.Secrets)
	s.renderService(w, p)
}

func (s *server) servicePost(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	redirect := "/"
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
		redirect = "/service?name=" + url.QueryEscape(name) + "&project=" + url.QueryEscape(cfg.Project) + "&env=" + url.QueryEscape(cfg.Environment) + "&path=" + url.QueryEscape(cfg.PathOrRoot())
		return http.StatusSeeOther, nil
	}()
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

// serviceError keeps the service name usable instead of trapping the page on a
// cURL that cannot be opened.
func (s *server) serviceError(w http.ResponseWriter, p servicePage, err error) {
	p.Err = p.Service + ": " + err.Error()
	p.Project, p.Envs, p.Folders, p.Secrets = "", nil, nil, nil
	s.renderService(w, p)
}

// filterSecrets keeps rows where every whitespace-separated term appears in the
// key or the value, ignoring case. One box searches both fields: "db internal"
// can match a key "DB_HOST" whose value is "db.internal".
func filterSecrets(items []infisical.Secret, q string) []infisical.Secret {
	terms := strings.Fields(strings.ToLower(q))
	if len(terms) == 0 {
		return items
	}
	out := items[:0:0]
	for _, s := range items {
		key, value := strings.ToLower(s.Key), strings.ToLower(s.Value)
		all := true
		for _, t := range terms {
			if !strings.Contains(key, t) && !strings.Contains(value, t) {
				all = false
				break
			}
		}
		if all {
			out = append(out, s)
		}
	}
	return out
}

// pathOptions lists root, the parents of the current folder, the folder itself
// and its subfolders, so the folder dropdown can navigate both ways without an
// extra button.
func pathOptions(current string, folders []infisical.Folder) []string {
	seen := map[string]bool{current: true}
	for p := current; p != "/" && p != ""; {
		p = parentPath(p)
		seen[p] = true
	}
	for _, f := range folders {
		if f.Path != "" {
			seen[f.Path] = true
		}
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool {
		if paths[i] == "/" {
			return true
		}
		if paths[j] == "/" {
			return false
		}
		return paths[i] < paths[j]
	})
	return paths
}

// parentPath returns the folder one level above p, never above "/".
func parentPath(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "/"
}

// serviceHref builds a /service URL for the given target, escaped for HTML.
func serviceHref(name, project, env, path string, showValues bool, query string) string {
	parts := []string{"name=" + url.QueryEscape(name)}
	if project != "" {
		parts = append(parts, "project="+url.QueryEscape(project))
	}
	if env != "" {
		parts = append(parts, "env="+url.QueryEscape(env))
	}
	if path != "" {
		parts = append(parts, "path="+url.QueryEscape(path))
	}
	if !showValues {
		parts = append(parts, "values=0")
	}
	if query != "" {
		parts = append(parts, "q="+url.QueryEscape(query))
	}
	return "/service?" + strings.Join(parts, "&")
}

func (s *server) renderService(w http.ResponseWriter, p servicePage) {
	renderPage(w, template.Must(template.New("service").Funcs(template.FuncMap{
		"href": serviceHref,
	}).Parse(serviceHTML)), p)
}
