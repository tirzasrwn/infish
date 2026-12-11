package ui

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infish/internal/store"
)

const testToken = "0123456789abcdef0123456789abcdef"

func newTestServer(t *testing.T) (string, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	srv := httptest.NewServer(NewHandler(dir, testToken))
	t.Cleanup(srv.Close)
	return dir, srv
}

func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func authCookie(t *testing.T, srv *httptest.Server) *http.Cookie {
	t.Helper()
	resp, err := noRedirectClient().Get(srv.URL + "/?t=" + testToken)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token visit status = %d, want 200", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("cookie flags = HttpOnly %v SameSite %v", c.HttpOnly, c.SameSite)
			}
			return c
		}
	}
	t.Fatalf("no %s cookie set on token visit", cookieName)
	return nil
}

func doPost(t *testing.T, srv *httptest.Server, path string, form url.Values, cookie *http.Cookie, origin, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func formPost(t *testing.T, srv *httptest.Server, path string, form url.Values, cookie *http.Cookie) *http.Response {
	t.Helper()
	return doPost(t, srv, path, form, cookie, srv.URL, "application/x-www-form-urlencoded")
}

func getWithCookie(t *testing.T, srv *httptest.Server, cookie *http.Cookie) (string, int) {
	t.Helper()
	return getPathWithCookie(t, srv, "/", cookie)
}

func getPathWithCookie(t *testing.T, srv *httptest.Server, path string, cookie *http.Cookie) (string, int) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), resp.StatusCode
}

func TestUnauthenticatedRejected(t *testing.T) {
	dir, srv := newTestServer(t)
	if err := store.New(dir).Write("svc", "curl https://example.test/SECRET"); err != nil {
		t.Fatal(err)
	}

	body, status := getWithCookie(t, srv, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d, want 401", status)
	}
	if strings.Contains(body, "SECRET") {
		t.Fatal("unauthenticated response leaked stored curl content")
	}

	resp := formPost(t, srv, "/save", url.Values{"name": {"x"}, "curl": {"curl x"}}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated save status = %d, want 401", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.curl")); !os.IsNotExist(err) {
		t.Fatalf("unauthenticated save created a file: %v", err)
	}

	cookie := authCookie(t, srv)
	body, status = getPathWithCookie(t, srv, "/edit?name=svc", cookie)
	if status != http.StatusOK {
		t.Fatalf("cookie GET status = %d, want 200", status)
	}
	if !strings.Contains(body, "SECRET") {
		t.Fatal("authenticated edit page did not include stored curl content")
	}
}

func TestAddEditDeleteRoundTrip(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)

	resp := formPost(t, srv, "/save", url.Values{"name": {"api"}, "curl": {"curl https://example.test/one"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("add status = %d, want 303", resp.StatusCode)
	}
	if got, err := st.Read("api"); err != nil || !strings.Contains(got, "/one") {
		t.Fatalf("stored api = %q, %v", got, err)
	}

	resp = formPost(t, srv, "/save", url.Values{"original": {"api"}, "name": {"api"}, "curl": {"curl https://example.test/two"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit status = %d, want 303", resp.StatusCode)
	}
	if got, _ := st.Read("api"); !strings.Contains(got, "/two") {
		t.Fatalf("edit did not update file: %q", got)
	}

	body, status := getWithCookie(t, srv, cookie)
	if status != http.StatusOK || !strings.Contains(body, "api") {
		t.Fatalf("list missing api: status %d", status)
	}
	edit, status := getPathWithCookie(t, srv, "/edit?name=api", cookie)
	if status != http.StatusOK || !strings.Contains(edit, "/two") {
		t.Fatalf("edit page missing updated curl: status %d", status)
	}

	resp = formPost(t, srv, "/delete", url.Values{"name": {"api"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Fatalf("file still exists after delete: %v", err)
	}
}

func TestRenameToExistingRefused(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.Write("one", "curl one"); err != nil {
		t.Fatal(err)
	}
	if err := st.Write("two", "curl two"); err != nil {
		t.Fatal(err)
	}

	resp := formPost(t, srv, "/save", url.Values{"original": {"one"}, "name": {"two"}, "curl": {"curl overwritten"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("rename onto existing status = %d, want 409", resp.StatusCode)
	}
	if got, _ := st.Read("two"); got != "curl two" {
		t.Fatalf("existing service overwritten: %q", got)
	}
	if got, _ := st.Read("one"); got != "curl one" {
		t.Fatalf("edited service changed: %q", got)
	}
}

func TestRenameMovesService(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	st := store.New(dir)
	if err := st.Write("one", "curl one"); err != nil {
		t.Fatal(err)
	}

	resp := formPost(t, srv, "/save", url.Values{"original": {"one"}, "name": {"three"}, "curl": {"curl three"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("rename status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "one.curl")); !os.IsNotExist(err) {
		t.Fatalf("old file still exists after rename: %v", err)
	}
	if got, err := st.Read("three"); err != nil || got != "curl three" {
		t.Fatalf("new file = %q, %v", got, err)
	}
	body, status := getWithCookie(t, srv, cookie)
	if status != http.StatusOK || !strings.Contains(body, "three") {
		t.Fatalf("list missing renamed service: status %d", status)
	}
}

func TestDeleteMissingIs404(t *testing.T) {
	_, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	resp := formPost(t, srv, "/delete", url.Values{"name": {"ghost"}}, cookie)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", resp.StatusCode)
	}
}

func TestXSSRoundTrip(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	hostile := "curl x </textarea><script>alert('xss')</script>"
	if err := store.New(dir).Write("evil", hostile); err != nil {
		t.Fatal(err)
	}

	body, status := getPathWithCookie(t, srv, "/edit?name=evil", cookie)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if strings.Contains(body, "</textarea><script>") {
		t.Fatal("stored curl rendered as raw markup")
	}
	if !strings.Contains(body, "&lt;/textarea&gt;&lt;script&gt;") {
		t.Fatal("stored curl was not HTML-escaped")
	}
	if strings.Contains(body, "<script>alert") {
		t.Fatal("script tag from stored curl reached the page")
	}
}

func TestTokenNotRendered(t *testing.T) {
	_, srv := newTestServer(t)
	resp, err := http.Get(srv.URL + "/?t=" + testToken)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), testToken) {
		t.Fatal("token rendered into the page")
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
}

func TestTextareaNewlinePreserved(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)
	if err := store.New(dir).Write("lead", "\ncurl leading"); err != nil {
		t.Fatal(err)
	}
	body, status := getPathWithCookie(t, srv, "/edit?name=lead", cookie)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(body, "spellcheck=\"false\">\n\ncurl leading</textarea>") {
		t.Fatal("leading newline in stored curl was not preserved")
	}
}

func TestCrossOriginPostRefused(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	resp := doPost(t, srv, "/save", url.Values{"name": {"api"}, "curl": {"curl x"}}, cookie, "http://evil.example", "application/x-www-form-urlencoded")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin POST status = %d, want 403", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Fatalf("cross-origin POST wrote a file: %v", err)
	}
}

func TestFormContentTypeRequired(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	resp := doPost(t, srv, "/save", url.Values{"name": {"api"}, "curl": {"curl x"}}, cookie, srv.URL, "text/plain")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain POST status = %d, want 415", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Fatalf("text/plain POST wrote a file: %v", err)
	}
}

func TestGitIgnoreWarning(t *testing.T) {
	top := t.TempDir()
	if err := os.MkdirAll(filepath.Join(top, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "curls")

	warn, entry := gitIgnoreWarning(dir)
	if !warn || entry != "curls/" {
		t.Fatalf("missing .gitignore: warn=%v entry=%q", warn, entry)
	}

	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("/curls/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if warn, entry := gitIgnoreWarning(dir); warn {
		t.Fatalf("covered dir warned about %q", entry)
	}

	if warn, _ := gitIgnoreWarning(t.TempDir()); warn {
		t.Fatal("dir outside a repo should not warn")
	}
}

func TestLocalhostResolvedBeforeListen(t *testing.T) {
	got, err := normalizeAddr("localhost:0")
	if err != nil {
		t.Fatalf("normalizeAddr(localhost:0): %v", err)
	}
	host, _, err := net.SplitHostPort(got)
	if err != nil {
		t.Fatalf("normalizeAddr(localhost:0) = %q: %v", got, err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		t.Fatalf("normalizeAddr(localhost:0) = %q, want an explicit loopback IP", got)
	}
}

func TestEmptyTokenRejected(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewHandler accepted an empty token")
		}
	}()
	NewHandler(t.TempDir(), "")
}

func TestAddrValidation(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "127.0.0.1:0", false},
		{"127.0.0.1:0", "127.0.0.1:0", false},
		{"127.1.2.3:8080", "127.1.2.3:8080", false},
		{"[::1]:0", "[::1]:0", false},
		{"0.0.0.0:0", "", true},
		{"192.168.1.10:8080", "", true},
		{"example.com:8080", "", true},
		{"127.0.0.1", "", true},
		{"127.0.0.1:99999", "", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.in), func(t *testing.T) {
			got, err := normalizeAddr(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("normalizeAddr(%q) = %q, want error", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeAddr(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("normalizeAddr(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestGitIgnoreWarningAncestor(t *testing.T) {
	top := t.TempDir()
	if err := os.MkdirAll(filepath.Join(top, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, ".gitignore"), []byte("/curls/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "curls", "infish")
	if warn, entry := gitIgnoreWarning(dir); warn {
		t.Fatalf("dir covered by ancestor entry warned about %q", entry)
	}
}

func TestSameOriginAllowedWithMismatchedHostHeader(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/save", strings.NewReader(url.Values{"name": {"api"}, "curl": {"curl x"}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://proxy.example")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); err != nil {
		t.Fatalf("file not written: %v", err)
	}
}

func TestCrossOriginPostWithCrossSiteFetchRefused(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/save", strings.NewReader(url.Values{"name": {"api"}, "curl": {"curl x"}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Fatalf("cross-site POST wrote a file: %v", err)
	}
}

func TestSameOriginAllowedBehindForwardedHost(t *testing.T) {
	dir, srv := newTestServer(t)
	cookie := authCookie(t, srv)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/save", strings.NewReader(url.Values{"name": {"api"}, "curl": {"curl x"}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://infish.example")
	req.Header.Set("X-Forwarded-Host", "infish.example")
	req.AddCookie(cookie)
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); err != nil {
		t.Fatalf("file not written: %v", err)
	}
}
