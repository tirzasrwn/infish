package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infish/internal/store"
)

const service = "my-api"

func fakeServe(t *testing.T, secrets []map[string]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1","name":"API"}}`)
		case "/api/v3/secrets/raw":
			if got := r.URL.Query().Get("workspaceId"); got != "p1" {
				t.Errorf("workspaceId = %q", got)
			}
			if got := r.URL.Query().Get("environment"); got != "prod" {
				t.Errorf("environment = %q", got)
			}
			if got := r.URL.Query().Get("secretPath"); got != "/apis" {
				t.Errorf("secretPath = %q", got)
			}
			body, _ := json.Marshal(map[string]any{"secrets": secrets})
			w.Write(body)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
}

func defaultSecrets() []map[string]string {
	return []map[string]string{
		{"secretKey": "ZED", "secretValue": "last", "type": "shared", "secretPath": "/apis"},
		{"secretKey": "DB_HOST", "secretValue": "db.internal", "type": "shared", "secretPath": "/apis"},
		{"secretKey": "DB_PASSWORD", "secretValue": "s3cret-password", "type": "shared", "secretPath": "/apis"},
	}
}

// bindService writes the cURL and config for a bound service into a temp store.
func bindService(t *testing.T, srv *httptest.Server, masked ...string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	st := store.New(dir)
	curl := fmt.Sprintf("curl '%s/api/v3/secrets/raw' -H 'Authorization: Bearer tok'", srv.URL)
	if err := st.Write(service, curl); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteConfig(service, store.Config{
		Project:     "p1",
		Environment: "prod",
		Path:        "/apis",
		MaskedKeys:  masked,
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestListsBoundTarget(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv, "DB_PASSWORD")

	code, out, errOut := runCLI(service)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	var got []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v %q", err, out)
	}
	if len(got) != 3 || got[0].Key != "DB_HOST" || got[1].Key != "DB_PASSWORD" || got[2].Key != "ZED" {
		t.Fatalf("items = %+v", got)
	}
	if got[1].Value != "s3cr*******word" {
		t.Fatalf("masked value = %q", got[1].Value)
	}
	if got[0].Value != "db.internal" {
		t.Fatalf("plain value = %q", got[0].Value)
	}
}

func TestSingleKeyPlainText(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv)

	code, out, errOut := runCLI(service, "DB_HOST")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if out != "db.internal\n" {
		t.Fatalf("out = %q", out)
	}
}

func TestSingleMaskedKey(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv, "DB_PASSWORD")

	code, out, _ := runCLI(service, "DB_PASSWORD")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if out != "s3cr*******word\n" {
		t.Fatalf("out = %q", out)
	}
}

func TestUnknownKey(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv)

	code, _, errOut := runCLI(service, "NOPE")
	if code != 1 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "secret not found") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestTableAndNoValues(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv, "DB_PASSWORD")

	code, out, errOut := runCLI(service, "--table")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "KEY") {
		t.Fatalf("table = %q", lines)
	}
	if !strings.Contains(out, "s3cr*******word") {
		t.Fatalf("masked value missing: %q", out)
	}

	code, out, _ = runCLI(service, "--table", "--no-values")
	if code != 0 {
		t.Fatalf("no-values code=%d", code)
	}
	if strings.Contains(out, "db.internal") || strings.Contains(out, "s3cr") {
		t.Fatalf("values leaked with --no-values: %q", out)
	}
}

func TestExportMasked(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv, "DB_PASSWORD")

	code, out, errOut := runCLI(service, "--export")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"DB_HOST=db.internal\n", `DB_PASSWORD="s3cr*******word"` + "\n", "ZED=last\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("export missing %q: %q", want, out)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv)

	cases := [][]string{
		{},
		{service, "KEY", "extra"},
		{service, "--export", "KEY"},
		{service, "--no-values", "KEY"},
		{service, "--no-values", "--export"},
		{"ui", "extra"},
	}
	for _, args := range cases {
		code, _, _ := runCLI(args...)
		if code != 2 {
			t.Fatalf("%v: code=%d, want 2", args, code)
		}
	}
}

func TestUnknownAndUnboundService(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)

	code, _, errOut := runCLI("nope")
	if code != 2 || !strings.Contains(errOut, "infish ui") {
		t.Fatalf("unknown service: code=%d stderr=%q", code, errOut)
	}

	st := store.New(dir)
	if err := st.Write("flat", "curl 'https://x/y' -H 'Authorization: Bearer t'"); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI("flat")
	if code != 2 || !strings.Contains(errOut, "no target") {
		t.Fatalf("unbound: code=%d stderr=%q", code, errOut)
	}
}

func TestCorruptConfigIsUsageError(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	dir := bindService(t, srv)
	if err := os.WriteFile(filepath.Join(dir, service+".json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(service)
	if code != 2 || !strings.Contains(errOut, "infish ui") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestMaskValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"abc", "***"},
		{"1234567", "1*****7"},
		{"12345678", "1******8"},
		{"123456789", "1234*6789"},
		{"héllo-wörld", "héll***örld"},
		{"秘密の値です秘密の値", "秘密の値**秘密の値"},
	}
	for _, c := range cases {
		got := maskValue(c.in)
		if got != c.want {
			t.Fatalf("maskValue(%q) = %q, want %q", c.in, got, c.want)
		}
		if len([]rune(got)) != len([]rune(c.in)) {
			t.Fatalf("maskValue(%q) length %d, want %d", c.in, len([]rune(got)), len([]rune(c.in)))
		}
	}
}

func TestAuditHasServiceOnly(t *testing.T) {
	t.Setenv("INFISH_AUDIT", "1")
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv, "DB_PASSWORD")

	code, _, errOut := runCLI(service)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	line := strings.TrimSpace(errOut)
	var audit map[string]any
	if err := json.Unmarshal([]byte(line), &audit); err != nil {
		t.Fatalf("audit %q: %v", line, err)
	}
	if audit["service"] != service || audit["cmd"] != "read" {
		t.Fatalf("audit = %v", audit)
	}
	for _, forbidden := range []string{"project", "env", "path"} {
		if _, ok := audit[forbidden]; ok {
			t.Fatalf("audit exposes %s: %v", forbidden, audit)
		}
	}
	for _, leak := range []string{"p1", "prod", "/apis", "db.internal", "s3cret"} {
		if strings.Contains(line, leak) {
			t.Fatalf("audit leaks %q: %s", leak, line)
		}
	}
}

func TestHelpDocumentsServiceOnlySurface(t *testing.T) {
	code, out, _ := runCLI("--help")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	for _, want := range []string{"infish <service>", "infish <service> <KEY>", "--export", "masked", "infish ui"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help missing %q", want)
		}
	}
	for _, gone := range []string{"envs <project>", "secrets <project>", "--curl-file", "-s, --service"} {
		if strings.Contains(out, gone) {
			t.Fatalf("help still documents %q", gone)
		}
	}
	code, _, errOut := runCLI()
	if code != 2 || !strings.Contains(errOut, "missing service name") {
		t.Fatalf("empty run: code=%d stderr=%q", code, errOut)
	}
}

func TestNoAuditByDefault(t *testing.T) {
	srv := fakeServe(t, defaultSecrets())
	defer srv.Close()
	bindService(t, srv)

	code, out, errOut := runCLI(service, "DB_HOST")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if out != "db.internal\n" {
		t.Fatalf("out = %q", out)
	}
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("stderr not empty: %q", errOut)
	}
}
