package infisical

import (
	"errors"
	"strings"
	"testing"
)

func TestParseCurl(t *testing.T) {
	input := `curl 'https://infisical.example/api/v1/workspace/abc?environment=dev' \
  -H 'accept: application/json' \
  -H 'authorization: Bearer tok123' \
  -b 'refreshToken=rt456; other=1' \
  -X GET`
	req, err := parseCurl(input)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if req.origin.Scheme != "https" || req.origin.Host != "infisical.example" {
		t.Fatalf("origin = %s://%s", req.origin.Scheme, req.origin.Host)
	}
	if req.bearer != "tok123" {
		t.Fatalf("bearer = %q", req.bearer)
	}
	if req.refresh != "rt456" {
		t.Fatalf("refresh = %q", req.refresh)
	}
	if got := req.headers.Get("Accept"); got != "application/json" {
		t.Fatalf("accept = %q", got)
	}
}

func TestParseCurlAcceptsLongOptions(t *testing.T) {
	input := `curl --url https://infisical.example/api/v1/folders --header 'Authorization: Bearer t' --cookie 'refreshToken=r' --request GET`
	req, err := parseCurl(input)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if req.bearer != "t" || req.refresh != "r" {
		t.Fatalf("bearer=%q refresh=%q", req.bearer, req.refresh)
	}
}

func TestParseCurlRefusals(t *testing.T) {
	cases := map[string]string{
		"post":        `curl 'https://infisical.example/api/v1/folders' -X POST -H 'Authorization: Bearer t'`,
		"put":         `curl 'https://infisical.example/api/v1/folders' --request PUT`,
		"missing url": `curl -H 'Authorization: Bearer t'`,
		"ftp":         `curl 'ftp://infisical.example/api/v1/folders'`,
		"not curl":    `wget https://infisical.example/api/v1/folders`,
		"body":        `curl 'https://infisical.example/api/v1/folders' -d '{"a":1}'`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := New(input)
			if err == nil {
				t.Fatal("want error")
			}
			if !errors.Is(err, ErrUsage) {
				t.Fatalf("want ErrUsage, got %v", err)
			}
		})
	}
}

func TestNewRequiresAuth(t *testing.T) {
	_, err := New(`curl 'https://infisical.example/api/v1/folders'`)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("want ErrUsage, got %v", err)
	}
}

func TestAllowed(t *testing.T) {
	ok := []struct{ method, path string }{
		{"GET", "/api/v1/workspace/p1"},
		{"GET", "/api/v1/workspace/slug/api"},
		{"GET", "/api/v2/organizations/org1/workspaces"},
		{"GET", "/api/v1/folders"},
		{"GET", "/api/v3/secrets/raw"},
		{"POST", "/api/v1/auth/token"},
	}
	for _, c := range ok {
		if !allowed(c.method, c.path) {
			t.Errorf("allowed(%s %s) = false", c.method, c.path)
		}
	}
	bad := []struct{ method, path string }{
		{"GET", "/api/v1/organizations"},
		{"GET", "/api/v1/workspace/p1/secrets"},
		{"DELETE", "/api/v1/folders"},
		{"POST", "/api/v1/folders"},
		{"GET", "/api/v1/auth/token"},
		{"GET", "/api/v1/workspace/../../etc"},
		{"GET", "/api/v1/workspace/"},
	}
	for _, c := range bad {
		if allowed(c.method, c.path) {
			t.Errorf("allowed(%s %s) = true", c.method, c.path)
		}
	}
}

func TestParseCurlCookieHeader(t *testing.T) {
	input := `curl 'https://x/api/v1/folders' -H 'Cookie: refreshToken=rt456; sid=1' -b 'other=2'`
	req, err := parseCurl(input)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if req.refresh != "rt456" {
		t.Fatalf("refresh = %q", req.refresh)
	}
	cookie := req.headers.Get("Cookie")
	if !strings.Contains(cookie, "refreshToken=rt456") || !strings.Contains(cookie, "other=2") {
		t.Fatalf("cookie = %q", cookie)
	}
}

func TestParseCurlRefusesLowercaseGet(t *testing.T) {
	_, err := parseCurl(`curl 'https://x/api/v1/folders' -X get`)
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("want ErrUsage, got %v", err)
	}
}

func TestParseCurlRefusesInsecure(t *testing.T) {
	for _, flag := range []string{"-k", "--insecure"} {
		_, err := parseCurl(`curl 'https://x/api/v1/folders' ` + flag + ` -H 'Authorization: Bearer t'`)
		if !errors.Is(err, ErrUsage) {
			t.Fatalf("%s: want ErrUsage, got %v", flag, err)
		}
	}
}

func TestMalformedHeaderNotEchoed(t *testing.T) {
	_, err := parseCurl(`curl 'https://x/api/v1/folders' -H 'refreshToken=supersecret'`)
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("error echoed the header value: %v", err)
	}
}
