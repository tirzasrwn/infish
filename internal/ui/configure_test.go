package ui

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"infish/internal/infisical"
	"infish/internal/store"
)

func TestSaveRedirectsToConfigure(t *testing.T) {
	_, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/save", url.Values{"name": {"api"}, "curl": {"curl https://example.test/one"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save status = %d, want 303", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/configure?service=api" {
		t.Fatalf("save redirect = %q, want /configure?service=api", got)
	}
}

func TestConfigureRequiresToken(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	resp, err := noRedirectClient().Get(srv.URL + "/configure?service=api")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestConfigureListsProjects(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	code, body := getAuthed(t, srv, "/configure?service=api")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "API (api)") {
		t.Fatalf("project dropdown missing: %s", body)
	}
	if len(fb.calls) != 1 || fb.calls[0] != "projects" {
		t.Fatalf("API calls = %v, want just projects", fb.calls)
	}
	if strings.Contains(body, "CURL-MARKER-TOKEN") {
		t.Fatal("stored cURL leaked into the page")
	}
}

func TestConfigureMissingCurlShowsError(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	code, body := getAuthed(t, srv, "/configure?service=ghost")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "stored curl") {
		t.Fatalf("error banner missing: %s", body)
	}
}

func TestConfigureListsEnvironments(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	_, body := getAuthed(t, srv, "/configure?service=api&project=p1")
	if fb.gotProject != "p1" {
		t.Fatalf("environments project = %q", fb.gotProject)
	}
	if !strings.Contains(body, "Production (prod)") {
		t.Fatalf("environment dropdown missing: %s", body)
	}
}

func TestConfigureListsFoldersWithParentLink(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	_, body := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path=/apis")
	if fb.gotPath != "/apis" {
		t.Fatalf("folders path = %q", fb.gotPath)
	}
	if !strings.Contains(body, "/configure?service=api&amp;project=p1&amp;env=prod&amp;path=%2F") {
		t.Fatalf("parent link missing: %s", body)
	}
	if !strings.Contains(body, `value="/apis"`) {
		t.Fatalf("folder option missing: %s", body)
	}
	if strings.Contains(body, `name="path" type="text"`) || strings.Contains(body, `type="text" name="path"`) {
		t.Fatalf("free-text path input rendered: %s", body)
	}
}

func TestConfigureListsSecretsWithMaskCheckboxes(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	fb.secrets = []infisical.Secret{
		{Key: "DB_HOST", Value: "db.internal"},
		{Key: "JWT_SECRET", Value: "s3cret"},
	}
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_HOST"},
	}); err != nil {
		t.Fatal(err)
	}

	_, body := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path=/apis")
	if fb.gotValues {
		t.Fatal("configure page requested secret values")
	}
	if !strings.Contains(body, `name="masked"`) {
		t.Fatalf("mask checkbox missing: %s", body)
	}
	if !strings.Contains(body, `value="DB_HOST" checked`) {
		t.Fatalf("masked key not pre-checked: %s", body)
	}
	if !strings.Contains(body, `value="JWT_SECRET">`) {
		t.Fatalf("unmasked key should not be checked: %s", body)
	}
	if strings.Contains(body, "db.internal") || strings.Contains(body, "s3cret") {
		t.Fatal("secret value rendered on the configure page")
	}
}

func TestConfigureOffersSaveAndClearOnEmptyFolder(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	fb.secrets = nil

	_, body := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path=/empty")
	if !strings.Contains(body, "No secrets at this path.") {
		t.Fatalf("empty-folder note missing: %s", body)
	}
	if !strings.Contains(body, "save target") {
		t.Fatalf("save button missing on empty folder: %s", body)
	}
	if !strings.Contains(body, `name="clear"`) {
		t.Fatalf("clear button missing on empty folder: %s", body)
	}
}

func TestConfigurePrefillsBoundTarget(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	if err := store.New(dir).WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_HOST"},
	}); err != nil {
		t.Fatal(err)
	}

	_, body := getAuthed(t, srv, "/configure?service=api")
	if fb.gotProject != "p1" || fb.gotEnv != "prod" || fb.gotPath != "/apis" {
		t.Fatalf("configure target = %q %q %q, want bound config", fb.gotProject, fb.gotEnv, fb.gotPath)
	}
	if !strings.Contains(body, `value="DB_HOST" checked`) {
		t.Fatalf("masked key not pre-checked from stored config: %s", body)
	}
}

func TestConfigureFolderDropdownIncludesCurrentPath(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	_, body := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path=/apis")
	if !strings.Contains(body, `<option value="/apis" selected>`) {
		t.Fatalf("current path not selected in folder dropdown: %s", body)
	}
	if !strings.Contains(body, ">..</a>") {
		t.Fatalf("parent link missing at nested path: %s", body)
	}

	_, root := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path=/")
	if strings.Contains(root, ">..</a>") {
		t.Fatalf("parent link rendered at root: %s", root)
	}
}

func TestConfigureSaveRequiresStoredCurl(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/configure", url.Values{
		"service": {"ghost"}, "project": {"p1"}, "environment": {"prod"}, "path": {"/apis"},
	}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if _, err := os.Stat(store.New(dir).ConfigPath("ghost")); !os.IsNotExist(err) {
		t.Fatalf("config written for a service without a cURL: %v", err)
	}
}

func TestConfigureSaveNormalizesPath(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/configure", url.Values{
		"service": {"api"}, "project": {"p1"}, "environment": {"prod"}, "path": {"apis"},
	}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	cfg, err := store.New(dir).ReadConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != "/apis" {
		t.Fatalf("path = %q, want /apis", cfg.Path)
	}
}

func TestConfigureSaveWritesConfig(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/configure", url.Values{
		"service":     {"api"},
		"project":     {"p1"},
		"environment": {"prod"},
		"path":        {"/apis"},
		"masked":      {"DB_HOST", "JWT_SECRET"},
	}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "/" {
		t.Fatalf("redirect = %q, want /", got)
	}

	cfg, err := store.New(dir).ReadConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Project != "p1" || cfg.Environment != "prod" || cfg.Path != "/apis" {
		t.Fatalf("stored config = %#v", cfg)
	}
	if !cfg.Masked("DB_HOST") || !cfg.Masked("JWT_SECRET") {
		t.Fatalf("masked keys = %v", cfg.MaskedKeys)
	}
}

func TestConfigureSaveRequiresTarget(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/configure", url.Values{"service": {"api"}, "project": {""}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if cfg, err := store.New(dir).ReadConfig("api"); err != nil || cfg.Bound() {
		t.Fatalf("config written on invalid target: %#v, %v", cfg, err)
	}
}

func TestConfigureClearRemovesConfig(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod"}); err != nil {
		t.Fatal(err)
	}

	resp := formPost(t, srv, "/configure", url.Values{"service": {"api"}, "clear": {"1"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(st.ConfigPath("api")); !os.IsNotExist(err) {
		t.Fatalf("config still exists after clear: %v", err)
	}
}

func TestBrowseUsesBoundConfig(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	if err := store.New(dir).WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"DB_HOST"},
	}); err != nil {
		t.Fatal(err)
	}

	code, body := getAuthed(t, srv, "/browse?service=api")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if fb.gotProject != "p1" || fb.gotEnv != "prod" || fb.gotPath != "/apis" {
		t.Fatalf("browse target = %q %q %q, want bound config", fb.gotProject, fb.gotEnv, fb.gotPath)
	}
	if !strings.Contains(body, "masked in CLI") {
		t.Fatalf("masked badge missing: %s", body)
	}
	if !strings.Contains(body, "db.internal") {
		t.Fatalf("human view should still show the value: %s", body)
	}
}

func TestBrowseExplicitTargetBeatsConfig(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	if err := store.New(dir).WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis",
	}); err != nil {
		t.Fatal(err)
	}

	if _, _ = getAuthed(t, srv, "/browse?service=api&path=/other"); fb.gotPath != "/other" {
		t.Fatalf("explicit path lost: %q", fb.gotPath)
	}
}

func TestListShowsBindingAndConfigureLink(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.Write("api", "curl x"); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis", MaskedKeys: []string{"A", "B"},
	}); err != nil {
		t.Fatal(err)
	}

	body, status := getWithCookie(t, srv, cookie)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(body, "/configure?service=api") {
		t.Fatalf("configure link missing: %s", body)
	}
	if !strings.Contains(body, "p1") || !strings.Contains(body, "prod") || !strings.Contains(body, "/apis") {
		t.Fatalf("binding details missing: %s", body)
	}
	if !strings.Contains(body, "2 masked") {
		t.Fatalf("masked count missing: %s", body)
	}
}

func TestDeleteRemovesConfig(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.Write("api", "curl x"); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteConfig("api", store.Config{Project: "p1", Environment: "prod"}); err != nil {
		t.Fatal(err)
	}

	resp := formPost(t, srv, "/delete", url.Values{"name": {"api"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if _, err := os.Stat(st.ConfigPath("api")); !os.IsNotExist(err) {
		t.Fatalf("config still exists after delete: %v", err)
	}
}

func TestListShowsServiceWithMalformedConfig(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.Write("api", "curl x"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.ConfigPath("api"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	body, status := getWithCookie(t, srv, cookie)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(body, "/configure?service=api") {
		t.Fatalf("service hidden by a malformed config: %s", body)
	}
	if !strings.Contains(body, "unbound") {
		t.Fatalf("malformed config not shown as unbound: %s", body)
	}
	if !strings.Contains(body, `action="/delete"`) {
		t.Fatalf("delete control missing for malformed config: %s", body)
	}
}

func TestDeleteRemovesOrphanConfig(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.WriteConfig("orphan", store.Config{Project: "p1", Environment: "prod"}); err != nil {
		t.Fatal(err)
	}

	resp := formPost(t, srv, "/delete", url.Values{"name": {"orphan"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("orphan delete status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(st.ConfigPath("orphan")); !os.IsNotExist(err) {
		t.Fatalf("orphan config still exists: %v", err)
	}
}

func TestBrowseWhitespaceParamFallsBackToConfig(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	if err := store.New(dir).WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis",
	}); err != nil {
		t.Fatal(err)
	}

	getAuthed(t, srv, "/browse?service=api&project=%20&env=%20&path=%20")
	if fb.gotProject != "p1" || fb.gotEnv != "prod" || fb.gotPath != "/apis" {
		t.Fatalf("browse target = %q %q %q, want bound config", fb.gotProject, fb.gotEnv, fb.gotPath)
	}
}

func TestBrowseExplicitProjectAndEnvBeatConfig(t *testing.T) {
	fb, srv, dir := newBrowseServer(t)
	if err := store.New(dir).WriteConfig("api", store.Config{
		Project: "p1", Environment: "prod", Path: "/apis",
	}); err != nil {
		t.Fatal(err)
	}

	getAuthed(t, srv, "/browse?service=api&project=p2&env=stage&path=/other")
	if fb.gotProject != "p2" || fb.gotEnv != "stage" || fb.gotPath != "/other" {
		t.Fatalf("explicit target lost: %q %q %q", fb.gotProject, fb.gotEnv, fb.gotPath)
	}
}

func TestConfigureEscapesTargetValues(t *testing.T) {
	fb, srv, _ := newBrowseServer(t)
	hostile := "<script>alert('x')</script>"
	fb.projects = []infisical.Project{{ID: "p1", Name: hostile, Slug: "api"}}
	fb.envs = []infisical.Environment{{Name: hostile, Slug: "prod"}}
	fb.secrets = []infisical.Secret{{Key: hostile}}

	_, body := getAuthed(t, srv, "/configure?service=api&project=p1&env=prod&path="+url.QueryEscape(hostile))
	if strings.Contains(body, "<script>") {
		t.Fatalf("unescaped value rendered: %s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped value missing: %s", body)
	}
}

func TestConfigureSecurityHeaders(t *testing.T) {
	_, srv, _ := newBrowseServer(t)
	cookie := authCookie(t, srv)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/configure?service=api", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	want := map[string]string{
		"Cache-Control":           "no-store",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	for h, v := range want {
		if got := resp.Header.Get(h); got != v {
			t.Fatalf("%s = %q, want %q", h, got, v)
		}
	}
}

func TestConfigurePostRefusesCrossOrigin(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := doPost(t, srv, "/configure", url.Values{
		"service": {"api"}, "project": {"p1"}, "environment": {"prod"}, "path": {"/apis"},
	}, cookie, "http://evil.example", "application/x-www-form-urlencoded")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if _, err := os.Stat(store.New(dir).ConfigPath("api")); !os.IsNotExist(err) {
		t.Fatalf("cross-origin POST wrote a config: %v", err)
	}
}

func TestConfigurePostRequiresFormContentType(t *testing.T) {
	_, srv, dir := newBrowseServer(t)
	cookie := authCookie(t, srv)

	resp := doPost(t, srv, "/configure", url.Values{
		"service": {"api"}, "project": {"p1"}, "environment": {"prod"}, "path": {"/apis"},
	}, cookie, srv.URL, "text/plain")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415", resp.StatusCode)
	}
	if _, err := os.Stat(store.New(dir).ConfigPath("api")); !os.IsNotExist(err) {
		t.Fatalf("text/plain POST wrote a config: %v", err)
	}
}
