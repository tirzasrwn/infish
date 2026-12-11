package infisical

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func jwtFor(org string) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"organizationId":"` + org + `"}`))
	return "header." + payload + ".signature"
}

func curlFor(srv *httptest.Server, token, cookies string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "curl '%s/api/v1/folders'", srv.URL)
	if token != "" {
		fmt.Fprintf(&b, " -H 'Authorization: Bearer %s'", token)
	}
	if cookies != "" {
		fmt.Fprintf(&b, " -b '%s'", cookies)
	}
	return b.String()
}

func newClient(t *testing.T, srv *httptest.Server, token, cookies string) *Client {
	t.Helper()
	c, err := New(curlFor(srv, token, cookies))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestProjects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/organizations/org1/workspaces" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+jwtFor("org1") {
			t.Errorf("auth = %q", got)
		}
		fmt.Fprint(w, `{"workspaces":[{"id":"p1","name":"API","slug":"api"}]}`)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Projects(t.Context())
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if len(got) != 1 || got[0].ID != "p1" || got[0].Slug != "api" || got[0].Name != "API" {
		t.Fatalf("got %+v", got)
	}
}

func TestProjectsWithoutOrgFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("no request expected")
	}))
	defer srv.Close()

	c := newClient(t, srv, "not-a-jwt", "")
	if _, err := c.Projects(t.Context()); err == nil {
		t.Fatal("want error")
	}
}

func TestEnvironments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/workspace/p1" {
			t.Errorf("path = %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"workspace":{"id":"p1","environments":[{"name":"Production","slug":"prod"}]}}`)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Environments(t.Context(), "p1")
	if err != nil {
		t.Fatalf("Environments: %v", err)
	}
	if len(got) != 1 || got[0].Slug != "prod" || got[0].Name != "Production" {
		t.Fatalf("got %+v", got)
	}
}

func TestEnvironmentsResolveSlug(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/workspace/prod-api":
			http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
		case "/api/v1/workspace/slug/prod-api":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1","environments":[{"name":"Dev","slug":"dev"}]}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Environments(t.Context(), "prod-api")
	if err != nil {
		t.Fatalf("Environments: %v", err)
	}
	if len(got) != 1 || got[0].Slug != "dev" {
		t.Fatalf("got %+v", got)
	}
	want := []string{"/api/v1/workspace/prod-api", "/api/v1/workspace/slug/prod-api", "/api/v1/workspace/p1"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v", calls)
	}
}

func TestFoldersQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			q := r.URL.Query()
			if q.Get("workspaceId") != "p1" || q.Get("environment") != "prod" || q.Get("path") != "/apps" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"folders":[{"name":"apps","path":"/apps"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Folders(t.Context(), "p1", "prod", "/apps")
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}
	if len(got) != 1 || got[0].Name != "apps" || got[0].Path != "/apps" {
		t.Fatalf("got %+v", got)
	}
}

func TestSecretsSortsAndSendsQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v3/secrets/raw":
			q := r.URL.Query()
			want := map[string]string{
				"workspaceId": "p1", "environment": "prod", "secretPath": "/",
				"viewSecretValue": "true", "recursive": "false", "include_imports": "false",
			}
			for k, v := range want {
				if q.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, q.Get(k), v)
				}
			}
			fmt.Fprint(w, `{"secrets":[
				{"secretKey":"ZED","secretValue":"z","type":"shared","secretPath":"/","secretComment":"cz"},
				{"secretKey":"ALPHA","secretValue":"a","type":"personal","secretPath":"/","secretComment":"ca"}
			]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Secrets(t.Context(), "p1", "prod", "/", SecretOptions{Values: true})
	if err != nil {
		t.Fatalf("Secrets: %v", err)
	}
	if len(got) != 2 || got[0].Key != "ALPHA" || got[1].Key != "ZED" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Value != "a" || got[0].Type != "personal" || got[0].Comment != "ca" || got[0].Path != "/" {
		t.Fatalf("mapping = %+v", got[0])
	}
}

func TestSecretsNoValues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v3/secrets/raw":
			if r.URL.Query().Get("viewSecretValue") != "false" {
				t.Errorf("viewSecretValue = %q", r.URL.Query().Get("viewSecretValue"))
			}
			fmt.Fprint(w, `{"secrets":[{"secretKey":"K","secretValue":"v"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Secrets(t.Context(), "p1", "prod", "/", SecretOptions{})
	if err != nil {
		t.Fatalf("Secrets: %v", err)
	}
	if len(got) != 1 || got[0].Value != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestRefreshCookieExchange(t *testing.T) {
	var exchanged atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RequestURI(), "minted-token") {
			t.Errorf("token leaked into request URI %q", r.URL.RequestURI())
		}
		for name, values := range r.Header {
			if strings.EqualFold(name, "Authorization") {
				continue
			}
			for _, v := range values {
				if strings.Contains(v, "minted-token") {
					t.Errorf("token leaked into header %s", name)
				}
			}
		}
		switch r.URL.Path {
		case "/api/v1/auth/token":
			if r.Method != http.MethodPost {
				t.Errorf("refresh method = %s", r.Method)
			}
			if c, err := r.Cookie("refreshToken"); err != nil || c.Value != "rt-secret" {
				t.Errorf("refresh cookie = %v", err)
			}
			exchanged.Add(1)
			fmt.Fprint(w, `{"token":"minted-token","organizationId":"org9"}`)
		case "/api/v2/organizations/org9/workspaces":
			if got := r.Header.Get("Authorization"); got != "Bearer minted-token" {
				t.Errorf("auth = %q", got)
			}
			fmt.Fprint(w, `{"workspaces":[{"id":"p1","name":"API","slug":"api"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, "", "refreshToken=rt-secret")
	if _, err := c.Projects(t.Context()); err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if exchanged.Load() != 1 {
		t.Fatalf("exchanges = %d", exchanged.Load())
	}
	if c.Status != http.StatusOK {
		t.Fatalf("status = %d", c.Status)
	}
}

func TestRetryOnceOnExpiredToken(t *testing.T) {
	oldTok := jwtFor("org1")
	var gets, exchanges atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/token":
			exchanges.Add(1)
			fmt.Fprint(w, `{"token":"new-token","organizationId":"org1"}`)
		case "/api/v2/organizations/org1/workspaces":
			gets.Add(1)
			if r.Header.Get("Authorization") == "Bearer "+oldTok {
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"message":"token expired","details":{}}`)
				return
			}
			if got := r.Header.Get("Authorization"); got != "Bearer new-token" {
				t.Errorf("auth = %q", got)
			}
			fmt.Fprint(w, `{"workspaces":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, oldTok, "refreshToken=rt")
	if _, err := c.Projects(t.Context()); err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if gets.Load() != 2 || exchanges.Load() != 1 {
		t.Fatalf("gets=%d exchanges=%d", gets.Load(), exchanges.Load())
	}
}

func TestForeignPathRefusedBeforeSending(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	_, _, err := c.do(t.Context(), http.MethodGet, "/api/v1/organizations", nil)
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("want ErrRefused, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("server hit %d times", hits.Load())
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	var evilHits atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
	}))
	defer evil.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			http.Redirect(w, r, evil.URL+"/stolen", http.StatusFound)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	if _, err := c.Folders(t.Context(), "p1", "prod", "/"); err == nil {
		t.Fatal("want error on redirect")
	}
	if evilHits.Load() != 0 {
		t.Fatalf("followed redirect %d times", evilHits.Load())
	}
}

func TestHostPinnedToCurlOrigin(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		fmt.Fprint(w, `{"workspaces":[]}`)
	}))
	defer srv.Close()

	// The copied path and query are ignored: only scheme+host are used.
	curl := fmt.Sprintf("curl '%s/evil/path?x=1' -H 'Authorization: Bearer %s'", srv.URL, jwtFor("org1"))
	c, err := New(curl)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := c.Projects(t.Context()); err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if len(paths) != 1 || paths[0] != "/api/v2/organizations/org1/workspaces" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestAuditHasNoToken(t *testing.T) {
	var buf strings.Builder
	if err := WriteAudit(&buf, AuditLine{Cmd: "secrets", Project: "p1", Env: "prod", Path: "/", Status: 200, MS: 12}); err != nil {
		t.Fatalf("WriteAudit: %v", err)
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &line); err != nil {
		t.Fatalf("audit is not JSON: %v (%q)", err, buf.String())
	}
	if line["cmd"] != "secrets" || line["status"] != float64(200) {
		t.Fatalf("line = %s", buf.String())
	}
	if strings.Contains(buf.String(), "minted-token") || strings.Contains(buf.String(), "rt-secret") {
		t.Fatalf("audit leaked a credential: %s", buf.String())
	}
}

func TestUnsafeProjectRefused(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	for _, project := range []string{"..", "../organizations", "a/b", ""} {
		if _, err := c.Environments(t.Context(), project); err == nil {
			t.Errorf("project %q: want error", project)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server hit %d times", hits.Load())
	}
}

func TestRefreshBeforeFirstRequestWithoutBearer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/token":
			fmt.Fprint(w, `{"token":"minted","organizationId":"org1"}`)
		case "/api/v1/workspace/p1":
			if got := r.Header.Get("Authorization"); got != "Bearer minted" {
				t.Errorf("auth = %q", got)
			}
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			if got := r.Header.Get("Authorization"); got != "Bearer minted" {
				t.Errorf("auth = %q", got)
			}
			fmt.Fprint(w, `{"folders":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, "", "refreshToken=rt")
	if _, err := c.Folders(t.Context(), "p1", "prod", "/"); err != nil {
		t.Fatalf("Folders: %v", err)
	}
}

func TestGzipResponseDecompressed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := `{"workspaces":[{"id":"p1","name":"API","slug":"api"}]}`
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			t.Errorf("accept-encoding = %q", r.Header.Get("Accept-Encoding"))
			fmt.Fprint(w, payload)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		if _, err := gz.Write([]byte(payload)); err != nil {
			t.Errorf("gzip write: %v", err)
		}
		if err := gz.Close(); err != nil {
			t.Errorf("gzip close: %v", err)
		}
	}))
	defer srv.Close()

	curl := fmt.Sprintf("curl '%s/api/v1/folders' --compressed -H 'accept-encoding: gzip, deflate, br, zstd' -H 'Authorization: Bearer %s'", srv.URL, jwtFor("org1"))
	c, err := New(curl)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	got, err := c.Projects(t.Context())
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if len(got) != 1 || got[0].ID != "p1" {
		t.Fatalf("got %+v", got)
	}
}

func TestProjectWithSpaceEscapedOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/api/v1/workspace/a%20b" {
			t.Errorf("request URI = %q", r.RequestURI)
		}
		fmt.Fprint(w, `{"workspace":{"id":"p1","environments":[]}}`)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	if _, err := c.Environments(t.Context(), "a b"); err != nil {
		t.Fatalf("Environments: %v", err)
	}
}

func TestEmptyListsAreNotNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			fmt.Fprint(w, `{}`)
		case "/api/v2/organizations/org1/workspaces":
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	envs, err := c.Environments(t.Context(), "p1")
	if err != nil {
		t.Fatalf("Environments: %v", err)
	}
	if envs == nil || len(envs) != 0 {
		t.Fatalf("envs = %#v", envs)
	}
	folders, err := c.Folders(t.Context(), "p1", "prod", "/")
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}
	if folders == nil || len(folders) != 0 {
		t.Fatalf("folders = %#v", folders)
	}
	projects, err := c.Projects(t.Context())
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if projects == nil || len(projects) != 0 {
		t.Fatalf("projects = %#v", projects)
	}
}

func TestSecretsSortedByKeyThenPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v3/secrets/raw":
			fmt.Fprint(w, `{"secrets":[
				{"secretKey":"A","secretValue":"z","secretPath":"/z"},
				{"secretKey":"A","secretValue":"a","secretPath":"/a"},
				{"secretKey":"B","secretValue":"b","secretPath":"/"}
			]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	got, err := c.Secrets(t.Context(), "p1", "prod", "/", SecretOptions{Values: true, Recursive: true})
	if err != nil {
		t.Fatalf("Secrets: %v", err)
	}
	want := []string{"/a", "/z", "/"}
	if len(got) != 3 || got[0].Path != want[0] || got[1].Path != want[1] || got[2].Path != want[2] {
		t.Fatalf("got %+v", got)
	}
}

func TestOrgFromJWTAfterRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/token":
			fmt.Fprintf(w, `{"token":%q}`, jwtFor("org1"))
		case "/api/v2/organizations/org1/workspaces":
			fmt.Fprint(w, `{"workspaces":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, "opaque-token", "refreshToken=rt")
	if _, err := c.Projects(t.Context()); err != nil {
		t.Fatalf("Projects: %v", err)
	}
}

func TestAPIErrorBodyTruncated(t *testing.T) {
	long := strings.Repeat("x", 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, long)
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	_, err := c.Projects(t.Context())
	if err == nil {
		t.Fatal("want error")
	}
	if len(err.Error()) > 400 {
		t.Fatalf("error message not truncated: %d bytes", len(err.Error()))
	}
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("error = %v", err)
	}
}

// Older instances answer 404 for /workspace/slug; the slug must still resolve
// through the project list.
func TestEnvironmentsResolveSlugViaProjectList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/organizations/org1/workspaces":
			fmt.Fprint(w, `{"workspaces":[{"id":"p1","name":"API","slug":"api"}]}`)
		case "/api/v1/workspace/api", "/api/v1/workspace/slug/api":
			http.NotFound(w, r)
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1","name":"API","slug":"api","environments":[{"name":"Production","slug":"prod"}]}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	envs, err := c.Environments(t.Context(), "api")
	if err != nil {
		t.Fatalf("Environments: %v", err)
	}
	if len(envs) != 1 || envs[0].Slug != "prod" {
		t.Fatalf("envs = %+v", envs)
	}
}

func TestFoldersFillMissingPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			fmt.Fprint(w, `{"folders":[{"name":"apis","path":""},{"name":"jobs","path":"/jobs"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newClient(t, srv, jwtFor("org1"), "")
	folders, err := c.Folders(t.Context(), "p1", "prod", "/")
	if err != nil {
		t.Fatalf("Folders: %v", err)
	}
	if len(folders) != 2 || folders[0].Path != "/apis" || folders[1].Path != "/jobs" {
		t.Fatalf("folders = %+v", folders)
	}
}
