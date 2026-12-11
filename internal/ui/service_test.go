package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infish/internal/infisical"
	"infish/internal/store"
)

type fakeBrowser struct {
	projects []infisical.Project
	envs     []infisical.Environment
	folders  []infisical.Folder
	secrets  []infisical.Secret

	gotProject, gotEnv, gotPath string
	wantValues                  bool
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
	if opts.Values != f.wantValues {
		return nil, &wrongValues{got: opts.Values, want: f.wantValues}
	}
	return f.secrets, nil
}

type wrongValues struct{ got, want bool }

func (e *wrongValues) Error() string { return "wrong Values option" }

const storedCurl = "curl 'https://infisical.example/api/v3/secrets/raw' -H 'Authorization: Bearer CURL-MARKER-TOKEN'"

func newServiceServer(t *testing.T) (*fakeBrowser, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(storedCurl), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBrowser{
		projects:   []infisical.Project{{ID: "p1", Name: "API", Slug: "api"}},
		envs:       []infisical.Environment{{Name: "Production", Slug: "prod"}},
		folders:    []infisical.Folder{{Name: "apis", Path: "/apis"}},
		secrets:    []infisical.Secret{{Key: "DB_HOST", Value: "db.internal", Type: "shared"}, {Key: "DB_PASSWORD", Value: "s3cret", Type: "shared"}},
		wantValues: true,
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

func TestServicePageRequiresToken(t *testing.T) {
	_, srv, _ := newServiceServer(t)
	resp, err := noRedirectClient().Get(srv.URL + "/service?name=api")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestListIsATable(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_PASSWORD"}}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	for _, want := range []string{"<table>", "<th>service</th>", "<th>target</th>", "p1 / prod / /apis", "1 masked", "/service?name=api", "/edit?name=api"} {
		if !strings.Contains(body, want) {
			t.Fatalf("list missing %q", want)
		}
	}
	if strings.Contains(body, "CURL-MARKER-TOKEN") {
		t.Fatal("stored cURL leaked into the list")
	}
}

func TestServicePageCombinesSecretsAndTarget(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_PASSWORD"}}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/service?name=api")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if fb.gotProject != "p1" || fb.gotEnv != "prod" || fb.gotPath != "/apis" {
		t.Fatalf("target = %q %q %q", fb.gotProject, fb.gotEnv, fb.gotPath)
	}
	for _, want := range []string{
		"<table", "API (api)", "Production (prod)", "DB_HOST", "db.internal",
		`name="masked" value="DB_PASSWORD" checked`, "/edit?name=api",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("service page missing %q", want)
		}
	}
	if strings.Contains(body, "CURL-MARKER-TOKEN") {
		t.Fatal("stored cURL leaked into the page")
	}
}

func TestServiceHideValuesAndEmptyFolder(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	fb.wantValues = false
	fb.secrets = nil

	code, body := getAuthed(t, srv, "/service?name=api&project=p1&env=prod&path=/apis&values=0")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if strings.Contains(body, "db.internal") {
		t.Fatal("value shown with values=0")
	}
	if !strings.Contains(body, "No secrets at this folder.") {
		t.Fatalf("empty note missing: %s", body)
	}
	for _, want := range []string{"save target", "clear target"} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty folder lost %q", want)
		}
	}
}

func TestServiceEscapesValues(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod"}); err != nil {
		t.Fatal(err)
	}
	fb.secrets = []infisical.Secret{{Key: `<img src=x onerror=1>`, Value: `<script>alert('x')</script>`}}

	_, body := getAuthed(t, srv, "/service?name=api&project=p1&env=prod")
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") {
		t.Fatal("secret key/value rendered unescaped")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped value missing: %s", body)
	}
}

func TestServiceSaveTargetAndClear(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)

	resp := formPost(t, srv, "/service", url.Values{
		"name":        {"api"},
		"project":     {"p1"},
		"environment": {"prod"},
		"path":        {"/apis"},
		"masked":      {"DB_PASSWORD", "JWT_SECRET"},
	}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save status = %d", resp.StatusCode)
	}
	cfg, err := st.ReadConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Bound() || cfg.Project != "p1" || cfg.Environment != "prod" || cfg.Path != "/apis" || len(cfg.MaskedKeys) != 2 {
		t.Fatalf("config = %+v", cfg)
	}

	resp = formPost(t, srv, "/service", url.Values{"name": {"api"}, "clear": {"1"}}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("clear status = %d", resp.StatusCode)
	}
	cfg, _ = st.ReadConfig("api")
	if cfg.Bound() {
		t.Fatalf("config still bound: %+v", cfg)
	}
}

func TestServiceSaveRejectsMissingCurl(t *testing.T) {
	_, srv, _ := newServiceServer(t)
	resp := formPost(t, srv, "/service", url.Values{
		"name": {"ghost"}, "project": {"p1"}, "environment": {"prod"},
	}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestEditPageAndSaveRedirect(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/edit?name=api")
	if code != 200 {
		t.Fatalf("edit status = %d", code)
	}
	if !strings.Contains(body, "CURL-MARKER-TOKEN") || !strings.Contains(body, "<textarea") {
		t.Fatalf("edit page missing the cURL: %s", body)
	}

	resp := formPost(t, srv, "/save", url.Values{"name": {"api"}, "original": {"api"}, "curl": {storedCurl}}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/service?name=api" {
		t.Fatalf("redirect = %q", got)
	}
	cfg, _ := st.ReadConfig("api")
	if !cfg.Bound() {
		t.Fatalf("save dropped the target: %+v", cfg)
	}
}

func TestDeleteRemovesConfig(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod"}); err != nil {
		t.Fatal(err)
	}
	resp := formPost(t, srv, "/delete", url.Values{"name": {"api"}}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if _, err := os.Stat(st.Path("api")); !os.IsNotExist(err) {
		t.Fatal("curl not removed")
	}
	if cfg, _ := st.ReadConfig("api"); cfg.Bound() {
		t.Fatal("config not removed")
	}
}

func TestLegacyUrlsRedirect(t *testing.T) {
	_, srv, _ := newServiceServer(t)
	cookie := authCookie(t, srv)
	for _, path := range []string{"/browse?service=api", "/configure?service=api&project=p1"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.AddCookie(cookie)
		resp, err := noRedirectClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/service?") {
			t.Fatalf("%s: status=%d location=%q", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestChangingProjectResetsEnvAndFolder(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	fb.projects = append(fb.projects, infisical.Project{ID: "p2", Name: "Other", Slug: "other"})

	code, body := getAuthed(t, srv, "/service?name=api&project=p2")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if fb.gotEnv != "" || fb.gotPath != "" {
		t.Fatalf("stale target used: env=%q path=%q", fb.gotEnv, fb.gotPath)
	}
	for _, call := range fb.calls {
		if strings.HasPrefix(call, "folders:") || strings.HasPrefix(call, "secrets:") {
			t.Fatalf("folder/secrets fetched after switching project: %v", fb.calls)
		}
	}
	if strings.Contains(body, `<option value="prod" selected`) {
		t.Fatal("environment stayed selected after switching project")
	}
	if strings.Contains(body, `id="path"`) {
		t.Fatal("folder selector rendered without an environment")
	}
}

func TestChangingEnvironmentResetsFolder(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/service?name=api&project=p1&env=dev")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	if fb.gotEnv != "dev" || fb.gotPath != "/" {
		t.Fatalf("target = env %q path %q, want dev /", fb.gotEnv, fb.gotPath)
	}
	if !strings.Contains(body, `<option value="/" selected>`) {
		t.Fatalf("folder did not reset to root: %s", body)
	}
}

func TestSelectorsAutoSubmit(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	_, body := getAuthed(t, srv, "/service?name=api")
	for _, id := range []string{"project", "env", "path"} {
		if !strings.Contains(body, `id="`+id+`" name="`+id+`" onchange="this.form.submit()"`) {
			t.Fatalf("%s select does not auto-submit", id)
		}
	}
}

func TestServiceHTMLIsBalanced(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	_, body := getAuthed(t, srv, "/service?name=api")
	for _, tag := range []string{"form", "div", "select", "table"} {
		open := strings.Count(body, "<"+tag) - strings.Count(body, "<"+tag+"/")
		closed := strings.Count(body, "</"+tag+">")
		if open != closed {
			t.Fatalf("%s tags unbalanced: %d open, %d closed", tag, open, closed)
		}
	}
}

func TestFolderDropdownIncludesParents(t *testing.T) {
	fb, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis/v2"}); err != nil {
		t.Fatal(err)
	}
	fb.folders = []infisical.Folder{{Name: "jobs", Path: "/apis/v2/jobs"}}

	_, body := getAuthed(t, srv, "/service?name=api")
	for _, want := range []string{`<option value="/">`, `<option value="/apis">`, `<option value="/apis/v2" selected>`, `<option value="/apis/v2/jobs">`} {
		if !strings.Contains(body, want) {
			t.Fatalf("folder option missing %q", want)
		}
	}
	if strings.Contains(body, "↑ up") {
		t.Fatal("up button still rendered")
	}
}

func TestActionsAboveTableAndNoBreadcrumb(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	_, body := getAuthed(t, srv, "/service?name=api")

	if !strings.Contains(body, `form="target-form"`) {
		t.Fatal("save/clear buttons are not wired to the target form")
	}
	save := strings.Index(body, "save target")
	table := strings.Index(body, "<table")
	if save < 0 || table < 0 || save > table {
		t.Fatalf("save action is not above the table: save=%d table=%d", save, table)
	}
	if strings.Contains(body, "p1 / prod") {
		t.Fatal("breadcrumb path line still rendered")
	}
	if strings.Count(body, "hide values") != 1 {
		t.Fatalf("hide values button count = %d", strings.Count(body, "hide values"))
	}
	controlsEnd := strings.Index(body, `</div>`)
	if i := strings.Index(body, "hide values"); i < 0 || i > save {
		t.Fatalf("hide values not near the selectors: hide=%d save=%d controlsEnd=%d", i, save, controlsEnd)
	}
}

func TestFilterIsClientSide(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis"}); err != nil {
		t.Fatal(err)
	}
	_, body := getAuthed(t, srv, "/service?name=api")
	for _, want := range []string{
		`id="secret-filter"`,
		`id="secret-table"`,
		`addEventListener("input"`,
		`id="filter-empty" hidden`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(body, `type="submit" formaction="/service"`) || strings.Contains(body, ">search</button>") {
		t.Fatal("search button still rendered")
	}
	if strings.Contains(body, `name="q"`) {
		t.Fatal("server-side search query input still rendered")
	}
}

func TestClonePageSuggestsNameAndCopiesConfig(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_PASSWORD"}}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/edit?name=api&clone=1")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	for _, want := range []string{`value="api-copy"`, `name="clone_from" value="api"`, "CURL-MARKER-TOKEN"} {
		if !strings.Contains(body, want) {
			t.Fatalf("clone page missing %q", want)
		}
	}

	resp := formPost(t, srv, "/save", url.Values{
		"name":       {"api-copy"},
		"original":   {""},
		"clone_from": {"api"},
		"curl":       {storedCurl},
	}, authCookie(t, srv))
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save status = %d", resp.StatusCode)
	}
	cfg, err := st.ReadConfig("api-copy")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Project != "p1" || cfg.Environment != "prod" || cfg.Path != "/apis" || len(cfg.MaskedKeys) != 1 {
		t.Fatalf("cloned config = %+v", cfg)
	}
	if got, err := st.Read("api-copy"); err != nil || !strings.Contains(got, "CURL-MARKER-TOKEN") {
		t.Fatalf("cloned curl = %q, %v", got, err)
	}
}

func TestCloneNameAvoidsExisting(t *testing.T) {
	_, srv, dir := newServiceServer(t)
	st := store.New(dir)
	if err := st.Write("api-copy", storedCurl); err != nil {
		t.Fatal(err)
	}
	_, body := getAuthed(t, srv, "/edit?name=api&clone=1")
	if !strings.Contains(body, `value="api-copy2"`) {
		t.Fatalf("collision not resolved: %s", body)
	}
}
