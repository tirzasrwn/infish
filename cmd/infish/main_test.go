package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"infish/internal/store"
)

func jwtFor(org string) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"organizationId":"` + org + `"}`))
	return "header." + payload + ".signature"
}

// fakeInfisical serves the read-only endpoints for project "p1" / env "prod".
func fakeInfisical(t *testing.T, secrets []map[string]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v2/organizations/org1/workspaces":
			fmt.Fprint(w, `{"workspaces":[
				{"id":"p1","name":"API","slug":"api"},
				{"id":"p2","name":"Worker","slug":"worker"}
			]}`)
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1","environments":[
				{"name":"Development","slug":"dev"},
				{"name":"Production","slug":"prod"}
			]}}`)
		case "/api/v1/workspace/api":
			http.NotFound(w, r)
		case "/api/v1/workspace/slug/api":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			fmt.Fprint(w, `{"folders":[
				{"name":"apps","path":"/apps"},
				{"name":"jobs","path":"/jobs"}
			]}`)
		case "/api/v3/secrets/raw":
			body, _ := json.Marshal(map[string]any{"secrets": secrets})
			w.Write(body)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
}

func curlText(srv *httptest.Server) string {
	return fmt.Sprintf("curl '%s/api/v1/folders' -H 'Authorization: Bearer %s'", srv.URL, jwtFor("org1"))
}

func runCLI(args []string, stdin string, piped bool) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errOut, piped)
	return code, out.String(), errOut.String()
}

func defaultSecrets() []map[string]string {
	return []map[string]string{
		{"secretKey": "ZED", "secretValue": "last", "type": "shared", "secretPath": "/", "secretComment": ""},
		{"secretKey": "ALPHA", "secretValue": "first", "type": "personal", "secretPath": "/", "secretComment": "note"},
	}
}

func TestProjectsJSON(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"projects", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := `[{"id":"p1","name":"API","slug":"api"},{"id":"p2","name":"Worker","slug":"worker"}]` + "\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestProjectsTable(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"--table", "projects", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	if fields := strings.Fields(lines[0]); strings.Join(fields, " ") != "ID NAME SLUG" {
		t.Fatalf("header = %q", lines[0])
	}
	if fields := strings.Fields(lines[1]); strings.Join(fields, " ") != "p1 API api" {
		t.Fatalf("row = %q", lines[1])
	}
}

func TestEnvsTable(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"envs", "api", "--table", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if fields := strings.Fields(lines[0]); strings.Join(fields, " ") != "NAME SLUG" {
		t.Fatalf("header = %q", lines[0])
	}
	if fields := strings.Fields(lines[1]); strings.Join(fields, " ") != "Development dev" {
		t.Fatalf("row = %q", lines[1])
	}
}

func TestFoldersJSON(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"folders", "p1", "prod", "--path", "/", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := `[{"name":"apps","path":"/apps"},{"name":"jobs","path":"/jobs"}]` + "\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestSecretsSortedJSON(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"secrets", "p1", "prod", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := `[{"key":"ALPHA","value":"first","type":"personal","path":"/","comment":"note"},` +
		`{"key":"ZED","value":"last","type":"shared","path":"/","comment":""}]` + "\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestSecretsNoValuesTable(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"secrets", "p1", "prod", "--no-values", "--table", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if fields := strings.Fields(lines[0]); strings.Join(fields, " ") != "KEY TYPE PATH" {
		t.Fatalf("header = %q", lines[0])
	}
	if fields := strings.Fields(lines[1]); strings.Join(fields, " ") != "ALPHA personal /" {
		t.Fatalf("row = %q", lines[1])
	}
}

func TestSecretsTable(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"secrets", "p1", "prod", "--table", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if fields := strings.Fields(lines[0]); strings.Join(fields, " ") != "KEY TYPE PATH VALUE" {
		t.Fatalf("header = %q", lines[0])
	}
	if fields := strings.Fields(lines[1]); strings.Join(fields, " ") != "ALPHA personal / first" {
		t.Fatalf("row = %q", lines[1])
	}
}

func TestGetSecret(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"get", "p1", "prod", "ZED", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := `{"key":"ZED","value":"last","type":"shared","path":"/","comment":""}` + "\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestGetSecretNotFound(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"get", "p1", "prod", "MISSING", "--curl", curlText(srv)}, "", false)
	if code != 1 {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if !strings.Contains(errOut, "secret not found") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestExportQuoting(t *testing.T) {
	secrets := []map[string]string{
		{"secretKey": "F", "secretValue": "$var"},
		{"secretKey": "B", "secretValue": "two words"},
		{"secretKey": "A", "secretValue": "plain"},
		{"secretKey": "C", "secretValue": "line1\nline2"},
		{"secretKey": "D", "secretValue": `quote"x`},
		{"secretKey": "E", "secretValue": `back\slash`},
	}
	srv := fakeInfisical(t, secrets)
	defer srv.Close()

	code, out, errOut := runCLI([]string{"export", "p1", "prod", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := strings.Join([]string{
		`A=plain`,
		`B="two words"`,
		`C="line1\nline2"`,
		`D="quote\"x"`,
		`E="back\\slash"`,
		`F="$var"`,
		``,
	}, "\n")
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		{},
		{"secrets", "p1"},
		{"bogus"},
	}
	for _, args := range cases {
		code, _, errOut := runCLI(args, "", false)
		if code != 2 {
			t.Fatalf("%v: code = %d", args, code)
		}
		if !strings.Contains(errOut, "usage:") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestEmptyPathIsUsageError(t *testing.T) {
	for _, args := range [][]string{
		{"projects", "--path", ""},
		{"projects", "--path="},
	} {
		code, _, errOut := runCLI(args, "", false)
		if code != 2 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
		if !strings.Contains(errOut, "non-empty value") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestNoInputIsUsageError(t *testing.T) {
	code, _, errOut := runCLI([]string{"projects"}, "", false)
	if code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errOut, "usage:") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestRefusedCurlExitsUsage(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()

	curl := fmt.Sprintf("curl '%s/api/v1/folders' -X POST -H 'Authorization: Bearer %s'", srv.URL, jwtFor("org1"))
	code, _, errOut := runCLI([]string{"projects", "--curl", curl}, "", false)
	if code != 2 {
		t.Fatalf("code = %d stderr = %s", code, errOut)
	}
	if hits != 0 {
		t.Fatalf("server hit %d times", hits)
	}
}

func TestStdinInput(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"projects"}, curlText(srv), true)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"id":"p1"`) {
		t.Fatalf("out = %q", out)
	}
}

func TestServiceInput(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(curlText(srv)), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI([]string{"-s", "api", "secrets", "p1", "prod"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "ALPHA") {
		t.Fatalf("out = %q", out)
	}
}

func TestAuditLineHasNoToken(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, _, errOut := runCLI([]string{"secrets", "p1", "prod", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	var audit map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(errOut)), &audit); err != nil {
		t.Fatalf("stderr is not one JSON line: %v (%q)", err, errOut)
	}
	if audit["cmd"] != "secrets" || audit["project"] != "p1" || audit["env"] != "prod" || audit["path"] != "/" {
		t.Fatalf("audit = %s", errOut)
	}
	if strings.Contains(errOut, jwtFor("org1")) || strings.Contains(errOut, "Bearer") {
		t.Fatalf("audit leaked credentials: %s", errOut)
	}
}

func TestAPIFailureExitOne(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
	}))
	defer srv.Close()

	code, _, errOut := runCLI([]string{"projects", "--curl", curlText(srv)}, "", false)
	if code != 1 {
		t.Fatalf("code = %d stderr = %s", code, errOut)
	}
	if strings.Contains(errOut, jwtFor("org1")) {
		t.Fatalf("stderr leaked token: %s", errOut)
	}
}

func TestFoldersTable(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"folders", "p1", "prod", "--table", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if fields := strings.Fields(lines[0]); strings.Join(fields, " ") != "NAME PATH" {
		t.Fatalf("header = %q", lines[0])
	}
	if fields := strings.Fields(lines[1]); strings.Join(fields, " ") != "apps /apps" {
		t.Fatalf("row = %q", lines[1])
	}
}

func TestRecursiveFlagSendsQuery(t *testing.T) {
	var recursive string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v3/secrets/raw":
			recursive = r.URL.Query().Get("recursive")
			fmt.Fprint(w, `{"secrets":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	code, _, errOut := runCLI([]string{"secrets", "p1", "prod", "--recursive", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if recursive != "true" {
		t.Fatalf("recursive = %q", recursive)
	}
}

func TestCurlFlagWinsOverStdin(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"projects", "--curl", curlText(srv)}, "garbage not a curl", true)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"id":"p1"`) {
		t.Fatalf("out = %q", out)
	}
}

func TestCurlFileAndPrecedence(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "copied.curl")
	if err := os.WriteFile(file, []byte(curlText(srv)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INFISH_CURLS_DIR", dir)

	cases := []struct {
		name  string
		args  []string
		stdin string
		piped bool
	}{
		{"curl-file", []string{"projects", "--curl-file", file}, "", false},
		{"curl-file-beats-stdin", []string{"projects", "--curl-file", file}, "garbage not a curl", true},
		{"curl-beats-curl-file", []string{"projects", "--curl", curlText(srv), "--curl-file", filepath.Join(dir, "missing.curl")}, "", false},
		{"curl-file-beats-service", []string{"projects", "-s", "missing", "--curl-file", file}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(tc.args, tc.stdin, tc.piped)
			if code != 0 {
				t.Fatalf("code=%d stderr=%s", code, errOut)
			}
			if !strings.Contains(out, `"id":"p1"`) {
				t.Fatalf("out = %q", out)
			}
		})
	}
}

func TestMissingInputFilesAreUsageErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)

	cases := [][]string{
		{"projects", "--curl-file", filepath.Join(dir, "missing.curl")},
		{"projects", "-s", "missing"},
		{"projects", "--curl-file", dir},
	}
	for _, args := range cases {
		code, _, errOut := runCLI(args, "", false)
		if code != 2 {
			t.Fatalf("%v: code = %d stderr = %s", args, code, errOut)
		}
		if !strings.Contains(errOut, "usage:") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestGetHonoursNoValues(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()

	code, out, errOut := runCLI([]string{"get", "p1", "prod", "ALPHA", "--no-values", "--curl", curlText(srv)}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := `{"key":"ALPHA","value":"","type":"personal","path":"/","comment":"note"}` + "\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestEmptyListsJson(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			fmt.Fprint(w, `{}`)
		case "/api/v3/secrets/raw":
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, cmd := range [][]string{
		{"envs", "p1"},
		{"folders", "p1", "prod"},
		{"secrets", "p1", "prod"},
	} {
		args := append([]string{}, cmd...)
		args = append(args, "--curl", curlText(srv))
		code, out, errOut := runCLI(args, "", false)
		if code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", cmd, code, errOut)
		}
		if out != "[]\n" {
			t.Fatalf("%v: out = %q", cmd, out)
		}
	}
}

func TestExportRejectsUnsafeKey(t *testing.T) {
	secrets := []map[string]string{{"secretKey": "BAD KEY", "secretValue": "x"}}
	srv := fakeInfisical(t, secrets)
	defer srv.Close()

	code, out, errOut := runCLI([]string{"export", "p1", "prod", "--curl", curlText(srv)}, "", false)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	if out != "" {
		t.Fatalf("out = %q", out)
	}
	if !strings.Contains(errOut, "BAD KEY") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestHelpText(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		code, out, errOut := runCLI(args, "", false)
		if code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
		for _, want := range []string{
			"READ-ONLY BY DESIGN",
			"INPUT — one of these",
			"COMMANDS",
			"projects",
			"get <project> <env> KEY",
			"--no-values",
			"OUTPUT",
			"JSON by default",
			"EXIT CODES",
			"NOTES FOR AGENTS",
			"skills/infish/SKILL.md",
			"bound target",
			"no positionals",
			"secrets prod",
			"usage error",
			"masked",
			"infish -s api get DB_HOST",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("%v: help missing %q", args, want)
			}
		}
		if strings.Contains(out, "usageLine") {
			t.Fatalf("%v: help looks like the one-line usage", args)
		}
	}
}

func TestForeignStoredCurlHint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	// A portsh/portlog-style curl with no Infisical credentials.
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte("curl 'http://portainer.example/api/endpoints/1/docker/containers/x/logs'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI([]string{"-s", "api", "projects"}, "", false)
	if code != 2 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "curls/infish/") {
		t.Fatalf("hint missing: %s", errOut)
	}
}

// storedService writes api.curl plus an optional config for service "api" and
// points INFISH_CURLS_DIR at the temp dir.
func storedService(t *testing.T, srv *httptest.Server, cfg store.Config) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(curlText(srv)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.New(dir).WriteConfig("api", cfg); err != nil {
		t.Fatal(err)
	}
}

// pathRecorder serves the endpoints needed by folders/secrets and records the
// path query parameter of each call.
func pathRecorder(t *testing.T, paths *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/folders":
			*paths = append(*paths, "folders:"+r.URL.Query().Get("path"))
			fmt.Fprint(w, `{}`)
		case "/api/v3/secrets/raw":
			*paths = append(*paths, "secrets:"+r.URL.Query().Get("secretPath"))
			fmt.Fprint(w, `{"secrets":[{"secretKey":"K","secretValue":"v"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestServiceConfigFillsSecretsDefaults(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	code, out, errOut := runCLI([]string{"-s", "api", "secrets"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"key":"ALPHA"`) {
		t.Fatalf("out = %q", out)
	}
	var audit map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(errOut)), &audit); err != nil {
		t.Fatalf("audit: %v (%q)", err, errOut)
	}
	if audit["project"] != "p1" || audit["env"] != "prod" || audit["path"] != "/" {
		t.Fatalf("audit = %s", errOut)
	}
}

func TestServiceConfigFillsEnvsFromZeroArgs(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	code, out, errOut := runCLI([]string{"-s", "api", "envs"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"slug":"prod"`) {
		t.Fatalf("out = %q", out)
	}
}

func TestServiceConfigDoesNotFillOnePositional(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	for _, args := range [][]string{
		{"-s", "api", "folders", "prod"},
		{"-s", "api", "secrets", "p1"},
		{"-s", "api", "export", "prod"},
	} {
		code, _, errOut := runCLI(args, "", false)
		if code != 2 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
		if !strings.Contains(errOut, "usage:") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestServiceConfigFillsGetFromOneArg(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	code, out, errOut := runCLI([]string{"-s", "api", "get", "ZED"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if out != `{"key":"ZED","value":"last","type":"shared","path":"/","comment":""}`+"\n" {
		t.Fatalf("out = %q", out)
	}
}

func TestServiceConfigPathDefaultAndExplicitOverride(t *testing.T) {
	var paths []string
	srv := pathRecorder(t, &paths)
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod", Path: "/apis"})

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-s", "api", "secrets"}, "secrets:/apis"},
		{[]string{"-s", "api", "folders"}, "folders:/apis"},
		{[]string{"-s", "api", "get", "K"}, "secrets:/apis"},
		{[]string{"-s", "api", "export"}, "secrets:/apis"},
		{[]string{"-s", "api", "secrets", "--path", "/chatbot"}, "secrets:/chatbot"},
		{[]string{"-s", "api", "get", "K", "--path", "/chatbot"}, "secrets:/chatbot"},
		{[]string{"-s", "api", "export", "--path", "/chatbot"}, "secrets:/chatbot"},
	} {
		paths = nil
		code, _, errOut := runCLI(tc.args, "", false)
		if code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", tc.args, code, errOut)
		}
		if len(paths) != 1 || paths[0] != tc.want {
			t.Fatalf("%v: paths = %v", tc.args, paths)
		}
	}
}

func TestServiceConfigExplicitArgsWin(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	code, _, errOut := runCLI([]string{"-s", "api", "secrets", "p1", "dev"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	var audit map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(errOut)), &audit); err != nil {
		t.Fatalf("audit: %v (%q)", err, errOut)
	}
	if audit["env"] != "dev" {
		t.Fatalf("audit = %s", errOut)
	}
}

func TestServiceConfigExplicitArgsWinAtRequest(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/workspace/p1":
			fmt.Fprint(w, `{"workspace":{"id":"p1"}}`)
		case "/api/v1/workspace/p2":
			fmt.Fprint(w, `{"workspace":{"id":"p2"}}`)
		case "/api/v3/secrets/raw":
			q := r.URL.Query()
			got = append(got, q.Get("workspaceId")+":"+q.Get("environment"))
			fmt.Fprint(w, `{"secrets":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	code, _, errOut := runCLI([]string{"-s", "api", "secrets", "p2", "dev"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if len(got) != 1 || got[0] != "p2:dev" {
		t.Fatalf("request target = %v", got)
	}
}

func TestBoundServiceStillRejectsWrongArgCounts(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	storedService(t, srv, store.Config{Project: "p1", Environment: "prod"})

	for _, args := range [][]string{
		{"-s", "api", "get", "KEY", "EXTRA"},
		{"-s", "api", "secrets", "p1", "prod", "EXTRA"},
	} {
		code, _, errOut := runCLI(args, "", false)
		if code != 2 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
		if !strings.Contains(errOut, "usage:") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestUnboundServiceHint(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(curlText(srv)), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI([]string{"-s", "api", "secrets"}, "", false)
	if code != 2 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "no stored service or no bound target") {
		t.Fatalf("hint missing: %s", errOut)
	}
	if !strings.Contains(errOut, "infish ui") {
		t.Fatalf("hint missing: %s", errOut)
	}
}

func TestCorruptConfigOnlyAffectsCommandsThatUseIt(t *testing.T) {
	srv := fakeInfisical(t, defaultSecrets())
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("INFISH_CURLS_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "api.curl"), []byte(curlText(srv)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"-s", "api", "projects"},
		{"-s", "api", "envs", "p1"},
	} {
		code, _, errOut := runCLI(args, "", false)
		if code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
	}
	for _, args := range [][]string{
		{"-s", "api", "secrets"},
		{"-s", "api", "folders"},
	} {
		code, _, errOut := runCLI(args, "", false)
		if code != 1 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut)
		}
		if !strings.Contains(errOut, "parse") {
			t.Fatalf("%v: stderr = %q", args, errOut)
		}
	}
}

func TestMaskValue(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"", "***"},
		{"1234567", "***"},
		{"12345678", "***"},
		{"123456789", "1234***6789"},
		{"héllo-wörld", "héll***örld"},
		{"秘密の値です秘密の値", "秘密の値***秘密の値"},
	} {
		got := maskValue(tc.in)
		if got != tc.want {
			t.Fatalf("maskValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("maskValue(%q) = %q is not valid UTF-8", tc.in, got)
		}
	}
}

func maskingSecrets() []map[string]string {
	return []map[string]string{
		{"secretKey": "DB_PASSWORD", "secretValue": "sk-abcdefwxyz"},
		{"secretKey": "JWT_SECRET", "secretValue": "short"},
		{"secretKey": "PLAIN", "secretValue": "visible"},
	}
}

func maskedConfig() store.Config {
	return store.Config{Project: "p1", Environment: "prod", MaskedKeys: []string{"DB_PASSWORD", "JWT_SECRET"}}
}

func TestMaskedValuesInJSON(t *testing.T) {
	srv := fakeInfisical(t, maskingSecrets())
	defer srv.Close()
	storedService(t, srv, maskedConfig())

	code, out, errOut := runCLI([]string{"-s", "api", "secrets"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"value":"sk-a***wxyz"`) {
		t.Fatalf("long value not masked: %q", out)
	}
	if !strings.Contains(out, `"value":"***"`) {
		t.Fatalf("short value not masked: %q", out)
	}
	if !strings.Contains(out, `"value":"visible"`) {
		t.Fatalf("unmasked value changed: %q", out)
	}
	for _, raw := range []string{"sk-abcdefwxyz", "short"} {
		if strings.Contains(errOut, raw) {
			t.Fatalf("stderr leaked %q: %q", raw, errOut)
		}
	}
}

func TestMaskedValuesInTable(t *testing.T) {
	srv := fakeInfisical(t, maskingSecrets())
	defer srv.Close()
	storedService(t, srv, maskedConfig())

	code, out, errOut := runCLI([]string{"-s", "api", "secrets", "--table"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "sk-a***wxyz") || !strings.Contains(out, "***") {
		t.Fatalf("table not masked: %q", out)
	}
	if strings.Contains(out, "sk-abcdefwxyz") {
		t.Fatalf("table leaked value: %q", out)
	}
}

func TestMaskedValuesInGet(t *testing.T) {
	srv := fakeInfisical(t, maskingSecrets())
	defer srv.Close()
	storedService(t, srv, maskedConfig())

	code, out, errOut := runCLI([]string{"-s", "api", "get", "DB_PASSWORD"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if out != `{"key":"DB_PASSWORD","value":"sk-a***wxyz","type":"","path":"/","comment":""}`+"\n" {
		t.Fatalf("out = %q", out)
	}
}

func TestMaskedValuesInExport(t *testing.T) {
	srv := fakeInfisical(t, maskingSecrets())
	defer srv.Close()
	storedService(t, srv, maskedConfig())

	code, out, errOut := runCLI([]string{"-s", "api", "export"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	want := "DB_PASSWORD=\"sk-a***wxyz\"\nJWT_SECRET=\"***\"\nPLAIN=visible\n"
	if out != want {
		t.Fatalf("out = %q", out)
	}
}

func TestMaskedValuesNoValuesUnchanged(t *testing.T) {
	srv := fakeInfisical(t, maskingSecrets())
	defer srv.Close()
	storedService(t, srv, maskedConfig())

	code, out, errOut := runCLI([]string{"-s", "api", "secrets", "--no-values"}, "", false)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if strings.Contains(out, "***") || !strings.Contains(out, `"value":""`) {
		t.Fatalf("out = %q", out)
	}
}
