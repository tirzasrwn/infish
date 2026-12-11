package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infish/internal/infisical"
)

type fakeBrowser struct {
	projects []infisical.Project
	envs     []infisical.Environment
	folders  []infisical.Folder
	secrets  []infisical.Secret

	gotProject, gotEnv, gotPath string
	gotValues                   bool
	calls                       []string
}

func (f *fakeBrowser) Projects(context.Context) ([]infisical.Project, error) {
	f.calls = append(f.calls, "projects")
	return f.projects, nil
}

func (f *fakeBrowser) Environments(_ context.Context, project string) ([]infisical.Environment, error) {
	f.calls = append(f.calls, "envs:"+project)
	f.gotProject = project
	return f.envs, nil
}

func (f *fakeBrowser) Folders(_ context.Context, project, env, path string) ([]infisical.Folder, error) {
	f.calls = append(f.calls, "folders:"+project+":"+env+":"+path)
	f.gotProject, f.gotEnv, f.gotPath = project, env, path
	return f.folders, nil
}

func (f *fakeBrowser) Secrets(_ context.Context, project, env, path string, opts infisical.SecretOptions) ([]infisical.Secret, error) {
	f.calls = append(f.calls, "secrets:"+project+":"+env+":"+path)
	f.gotProject, f.gotEnv, f.gotPath = project, env, path
	f.gotValues = opts.Values
	return f.secrets, nil
}

// newBrowseServer stores a cURL under "api" and returns a handler whose client
// constructor always yields the fake.
func newBrowseServer(t *testing.T) (*fakeBrowser, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	const storedCurl = "curl 'https://infisical.example/api/v1/folders' -H 'Authorization: Bearer CURL-MARKER-TOKEN'"
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(storedCurl), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBrowser{
		projects: []infisical.Project{{ID: "p1", Name: "API", Slug: "api"}},
		envs:     []infisical.Environment{{Name: "Production", Slug: "prod"}},
		folders:  []infisical.Folder{{Name: "apis", Path: "/apis"}},
		secrets:  []infisical.Secret{{Key: "DB_HOST", Value: "db.internal", Type: "shared"}},
	}
	open := func(curl string) (browser, error) {
		if curl != storedCurl {
			t.Errorf("constructor got %q", curl)
		}
		return fb, nil
	}
	srv := httptest.NewServer(newHandler(dir, testToken, open))
	t.Cleanup(srv.Close)
	return fb, srv, dir
}

func getAuthed(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	cookie := authCookie(t, srv)
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestBrowseRequiresToken(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	resp, err := noRedirectClient().Get(srv.URL + "/browse?service=api")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestBrowseListsServicesWithoutCallingAPI(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	code, body := getAuthed(t, srv, "/browse")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "/browse?service=api") {
		t.Fatalf("service link missing: %s", body)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("API calls before a service was picked: %v", fb.calls)
	}
	if strings.Contains(body, "CURL-MARKER-TOKEN") {
		t.Fatal("stored cURL leaked into the page")
	}
}

func TestBrowseProjectThenEnvThenSecrets(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)

	_, body := getAuthed(t, srv, "/browse?service=api")
	if !strings.Contains(body, "API (api)") {
		t.Fatalf("project list missing: %s", body)
	}

	_, body = getAuthed(t, srv, "/browse?service=api&project=p1")
	if fb.gotProject != "p1" {
		t.Fatalf("envs project = %q", fb.gotProject)
	}
	if !strings.Contains(body, "Production (prod)") {
		t.Fatalf("environment list missing: %s", body)
	}

	code, body := getAuthed(t, srv, "/browse?service=api&project=p1&env=prod&path=/apis")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if fb.gotEnv != "prod" || fb.gotPath != "/apis" {
		t.Fatalf("target = %q %q", fb.gotEnv, fb.gotPath)
	}
	if !strings.Contains(body, "DB_HOST") || !strings.Contains(body, "db.internal") {
		t.Fatalf("secret row missing: %s", body)
	}
	if !strings.Contains(body, "/apis") {
		t.Fatalf("path missing: %s", body)
	}
	if strings.Contains(body, "CURL-MARKER-TOKEN") {
		t.Fatal("stored cURL leaked into the page")
	}
}

func TestBrowseHideValues(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	_, body := getAuthed(t, srv, "/browse?service=api&project=p1&env=prod&path=/apis&values=0")
	if !strings.Contains(body, "DB_HOST") {
		t.Fatalf("key missing: %s", body)
	}
	if strings.Contains(body, "db.internal") {
		t.Fatalf("value shown with values=0: %s", body)
	}
}

func TestBrowseEscapesSecretValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte("curl 'https://x/y'"), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBrowser{
		projects: []infisical.Project{{ID: "p1", Name: "API"}},
		envs:     []infisical.Environment{{Slug: "prod"}},
		secrets:  []infisical.Secret{{Key: "X", Value: `<script>alert('x')</script>`}},
	}
	srv := httptest.NewServer(newHandler(dir, testToken, func(string) (browser, error) { return fb, nil }))
	t.Cleanup(srv.Close)

	_, body := getAuthed(t, srv, "/browse?service=api&project=p1&env=prod")
	if strings.Contains(body, "<script>alert") {
		t.Fatal("secret value rendered unescaped")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped value missing: %s", body)
	}
}

func TestBrowseMissingServiceKeepsPageUsable(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	code, body := getAuthed(t, srv, "/browse?service=nope")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "stored curl") || !strings.Contains(body, "/browse?service=api") {
		t.Fatalf("error or service list missing: %s", body)
	}
}
