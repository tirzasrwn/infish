// Package infisical reads Infisical secrets through a cURL copied from the web UI.
// It only ever issues GET requests against a fixed endpoint allowlist, plus the
// POST used to exchange the refreshToken cookie for an access token.
package infisical

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrRefused reports a request this client will not send.
var ErrRefused = errors.New("request refused")

// ErrNotFound is returned by the CLI helpers when a secret key is absent.
var ErrNotFound = errors.New("secret not found")

type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type Environment struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Secret struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	Comment string `json:"comment"`
}

type SecretOptions struct {
	Values    bool
	Recursive bool
}

// Client talks to one Infisical instance using the headers of a copied cURL.
type Client struct {
	origin  *url.URL
	header  http.Header
	refresh string
	http    *http.Client

	token      string
	orgID      string
	workspaces map[string]workspace

	// Status is the HTTP status of the last response; 0 when no response was
	// received. The CLI reads it when writing the audit line.
	Status int
}

type workspace struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Slug         string        `json:"slug"`
	Environments []Environment `json:"environments"`
}

func New(curlText string) (*Client, error) {
	req, err := parseCurl(curlText)
	if err != nil {
		return nil, err
	}
	if req.bearer == "" && req.refresh == "" {
		return nil, usageError("cURL has no Authorization bearer token or refreshToken cookie; this is not an Infisical cURL (portsh/portlog/doklog store theirs in curls/<name>.curl, infish in curls/infish/<name>.curl)")
	}
	return &Client{
		origin:     req.origin,
		header:     req.headers,
		refresh:    req.refresh,
		token:      req.bearer,
		workspaces: map[string]workspace{},
		http: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// apiError carries the HTTP status so callers can fall back on 404/400.
type apiError struct {
	path    string
	status  int
	message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s: HTTP %d: %s", e.path, e.status, e.message)
}

func newAPIError(path string, status int, body []byte) error {
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	_ = json.Unmarshal(body, &payload)
	msg := payload.Message
	if msg == "" {
		msg = payload.Error
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return &apiError{path: path, status: status, message: truncate(msg, 300)}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func statusOf(err error) int {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.status
	}
	return 0
}

// allowed is the whole read-only surface: fixed paths, GET only, plus the one
// refresh POST.
func allowed(method, path string) bool {
	p := strings.TrimSuffix(path, "/")
	seg := strings.Split(strings.TrimPrefix(p, "/"), "/")
	switch method {
	case http.MethodGet:
		switch {
		case len(seg) == 4 && seg[0] == "api" && seg[1] == "v1" && seg[2] == "workspace" && seg[3] != "":
			return true
		case len(seg) == 5 && seg[0] == "api" && seg[1] == "v1" && seg[2] == "workspace" && seg[3] == "slug" && seg[4] != "":
			return true
		case len(seg) == 5 && seg[0] == "api" && seg[1] == "v2" && seg[2] == "organizations" && seg[3] != "" && seg[4] == "workspaces":
			return true
		case p == "/api/v1/folders":
			return true
		case p == "/api/v3/secrets/raw":
			return true
		}
	case http.MethodPost:
		return p == "/api/v1/auth/token"
	}
	return false
}

func (c *Client) endpoint(path string, q url.Values) string {
	u := &url.URL{Scheme: c.origin.Scheme, Host: c.origin.Host, Path: path}
	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// do sends one allowlisted request and returns the body. A 401 with an expired
// token triggers a single refresh and a single retry.
func (c *Client) do(ctx context.Context, method, path string, q url.Values) ([]byte, int, error) {
	if !allowed(method, path) {
		return nil, 0, fmt.Errorf("%w: %s %s is not on the allowlist", ErrRefused, method, path)
	}
	if c.token == "" && c.refresh != "" {
		if err := c.refreshToken(ctx); err != nil {
			return nil, 0, err
		}
	}
	rawURL := c.endpoint(path, q)

	body, status, err := c.send(ctx, method, rawURL, "", nil)
	if status == http.StatusUnauthorized && c.refresh != "" && c.token != "" && tokenRejected(body) {
		if rerr := c.refreshToken(ctx); rerr != nil {
			return body, status, rerr
		}
		return c.send(ctx, method, rawURL, "", nil)
	}
	if err != nil {
		return body, status, err
	}
	return body, status, nil
}

func tokenRejected(body []byte) bool {
	msg := strings.ToLower(string(body))
	return strings.Contains(msg, "token expired") || strings.Contains(msg, "stalesession") || strings.Contains(msg, "token is expired")
}

func (c *Client) send(ctx context.Context, method, rawURL, cookie string, body io.Reader) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, 0, err
	}
	for name, values := range c.header {
		if strings.EqualFold(name, "Cookie") || strings.EqualFold(name, "Authorization") {
			continue
		}
		for _, v := range values {
			req.Header.Add(name, v)
		}
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	} else if v := c.header.Get("Cookie"); v != "" {
		req.Header.Set("Cookie", v)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	c.Status = resp.StatusCode
	if resp.StatusCode >= 300 {
		return data, resp.StatusCode, newAPIError(req.URL.Path, resp.StatusCode, data)
	}
	return data, resp.StatusCode, nil
}

func (c *Client) refreshToken(ctx context.Context) error {
	if c.refresh == "" {
		return errors.New("no refreshToken cookie in the copied cURL")
	}
	rawURL := c.endpoint("/api/v1/auth/token", nil)
	body, _, err := c.send(ctx, http.MethodPost, rawURL, "refreshToken="+c.refresh, nil)
	if err != nil {
		return fmt.Errorf("refresh access token: %w", err)
	}
	var payload struct {
		Token          string `json:"token"`
		OrganizationID string `json:"organizationId"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("refresh access token: invalid response: %w", err)
	}
	if payload.Token == "" {
		return errors.New("refresh access token: response has no token")
	}
	c.token = payload.Token
	c.orgID = payload.OrganizationID
	return nil
}

func (c *Client) getJSON(ctx context.Context, path string, q url.Values, v any) error {
	body, _, err := c.do(ctx, http.MethodGet, path, q)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s: invalid JSON response: %w", path, err)
	}
	return nil
}

// organization finds the org id in the access token claims, then in a refresh
// response. It never trusts anything from the copied URL path.
func (c *Client) organization(ctx context.Context) (string, error) {
	if c.orgID != "" {
		return c.orgID, nil
	}
	if org := organizationFromJWT(c.token); org != "" {
		c.orgID = org
		return org, nil
	}
	if c.refresh != "" {
		if err := c.refreshToken(ctx); err != nil {
			return "", err
		}
		if c.orgID != "" {
			return c.orgID, nil
		}
		if org := organizationFromJWT(c.token); org != "" {
			c.orgID = org
			return org, nil
		}
	}
	return "", errors.New("cannot determine organization id from the copied session; copy a cURL from a logged-in project page")
}

func organizationFromJWT(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		OrganizationID string `json:"organizationId"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return claims.OrganizationID
}

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	org, err := c.organization(ctx)
	if err != nil {
		return nil, err
	}
	if !safePathSegment(org) {
		return nil, errors.New("organization id from the session is not a plain id; copy a cURL from a logged-in project page")
	}
	var out struct {
		Workspaces []Project `json:"workspaces"`
	}
	path := "/api/v2/organizations/" + org + "/workspaces"
	if err := c.getJSON(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Workspaces == nil {
		out.Workspaces = []Project{}
	}
	return out.Workspaces, nil
}

// findWorkspace resolves a project id or slug to its workspace, caching the
// result for the rest of the run.
func (c *Client) findWorkspace(ctx context.Context, project string) (workspace, error) {
	if !safePathSegment(project) {
		return workspace{}, usageError("invalid project %q", project)
	}
	if ws, ok := c.workspaces[project]; ok {
		return ws, nil
	}
	ws, err := c.fetchWorkspace(ctx, "/api/v1/workspace/"+project)
	if err != nil && (statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusBadRequest) {
		ws, err = c.fetchWorkspace(ctx, "/api/v1/workspace/slug/"+project)
		if err != nil && (statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusBadRequest) {
			// Older instances have no slug route; match the slug from the
			// project list the user can already see.
			ws, err = c.workspaceBySlug(ctx, project)
		}
		if err == nil && ws.ID != "" && ws.Environments == nil {
			// The slug lookup answers with the workspace id; the detail call
			// carries environments and the display name.
			if detail, derr := c.fetchWorkspace(ctx, "/api/v1/workspace/"+ws.ID); derr == nil {
				ws = detail
			}
		}
	}
	if err != nil {
		return workspace{}, err
	}
	c.workspaces[project] = ws
	if ws.ID != "" {
		c.workspaces[ws.ID] = ws
	}
	if ws.Slug != "" {
		c.workspaces[ws.Slug] = ws
	}
	return ws, nil
}

// workspaceBySlug finds a project by slug through the project list, for
// instances without the /workspace/slug route.
func (c *Client) workspaceBySlug(ctx context.Context, slug string) (workspace, error) {
	projects, err := c.Projects(ctx)
	if err != nil {
		return workspace{}, err
	}
	for _, p := range projects {
		if p.Slug != slug {
			continue
		}
		return c.fetchWorkspace(ctx, "/api/v1/workspace/"+p.ID)
	}
	return workspace{}, fmt.Errorf("project %q: not found in the project list", slug)
}

func (c *Client) fetchWorkspace(ctx context.Context, path string) (workspace, error) {
	var out struct {
		Workspace workspace `json:"workspace"`
	}
	if err := c.getJSON(ctx, path, nil, &out); err != nil {
		return workspace{}, err
	}
	if out.Workspace.ID == "" {
		return workspace{}, fmt.Errorf("%s: response has no workspace id", path)
	}
	return out.Workspace, nil
}

func (c *Client) Environments(ctx context.Context, project string) ([]Environment, error) {
	ws, err := c.findWorkspace(ctx, project)
	if err != nil {
		return nil, err
	}
	if ws.Environments == nil {
		return []Environment{}, nil
	}
	return ws.Environments, nil
}

func (c *Client) Folders(ctx context.Context, project, env, path string) ([]Folder, error) {
	ws, err := c.findWorkspace(ctx, project)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("workspaceId", ws.ID)
	q.Set("environment", env)
	q.Set("path", pathOrRoot(path))

	var out struct {
		Folders []Folder `json:"folders"`
	}
	if err := c.getJSON(ctx, "/api/v1/folders", q, &out); err != nil {
		return nil, err
	}
	if out.Folders == nil {
		return []Folder{}, nil
	}
	for i := range out.Folders {
		if out.Folders[i].Path == "" {
			out.Folders[i].Path = strings.TrimSuffix(pathOrRoot(path), "/") + "/" + out.Folders[i].Name
		}
	}
	return out.Folders, nil
}

func (c *Client) Secrets(ctx context.Context, project, env, path string, opts SecretOptions) ([]Secret, error) {
	ws, err := c.findWorkspace(ctx, project)
	if err != nil {
		return nil, err
	}
	secretPath := pathOrRoot(path)
	q := url.Values{}
	q.Set("workspaceId", ws.ID)
	q.Set("environment", env)
	q.Set("secretPath", secretPath)
	q.Set("viewSecretValue", strconv.FormatBool(opts.Values))
	q.Set("recursive", strconv.FormatBool(opts.Recursive))
	q.Set("include_imports", "false")

	var out struct {
		Secrets []struct {
			Key     string `json:"secretKey"`
			Value   string `json:"secretValue"`
			Type    string `json:"type"`
			Path    string `json:"secretPath"`
			Comment string `json:"secretComment"`
		} `json:"secrets"`
	}
	if err := c.getJSON(ctx, "/api/v3/secrets/raw", q, &out); err != nil {
		return nil, err
	}

	secrets := make([]Secret, 0, len(out.Secrets))
	for _, s := range out.Secrets {
		secret := Secret{
			Key:     s.Key,
			Value:   s.Value,
			Type:    s.Type,
			Path:    pathOrRoot(s.Path),
			Comment: s.Comment,
		}
		if !opts.Values {
			secret.Value = ""
		}
		secrets = append(secrets, secret)
	}
	sort.SliceStable(secrets, func(i, j int) bool {
		if secrets[i].Key != secrets[j].Key {
			return secrets[i].Key < secrets[j].Key
		}
		return secrets[i].Path < secrets[j].Path
	})
	return secrets, nil
}

func pathOrRoot(path string) string {
	if path == "" {
		return "/"
	}
	return path
}

// safePathSegment keeps ids and slugs from turning into extra path segments,
// which could reach an endpoint outside the allowlist after server-side
// normalization.
func safePathSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\?#")
}
