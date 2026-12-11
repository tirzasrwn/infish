package infisical

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// curlRequest is the subset of a copied cURL that this tool trusts: the
// scheme+host to contact, the headers to replay, and the credentials found in
// them. The path in the copied URL is deliberately dropped.
type curlRequest struct {
	origin  *url.URL
	headers http.Header
	bearer  string
	refresh string
}

func usageError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}

func parseCurl(input string) (curlRequest, error) {
	words, err := shellWords(input)
	if err != nil {
		return curlRequest{}, usageError("parse cURL command: %v", err)
	}
	if len(words) == 0 || words[0] != "curl" {
		return curlRequest{}, usageError("input must begin with curl")
	}

	req := curlRequest{headers: make(http.Header)}
	var rawURL, method string
	var cookies []string

	for i := 1; i < len(words); i++ {
		switch words[i] {
		case "-H", "--header":
			i++
			if i >= len(words) {
				return curlRequest{}, usageError("missing header value")
			}
			name, value, ok := strings.Cut(words[i], ":")
			if !ok {
				return curlRequest{}, usageError("a -H/--header value is not in 'Name: value' form; refusing to echo it")
			}
			name = strings.TrimSpace(name)
			value = strings.TrimSpace(value)
			switch {
			case strings.EqualFold(name, "Authorization"):
				token, ok := bearerToken(value)
				if !ok {
					return curlRequest{}, usageError("Authorization header is not a Bearer token; copy a request from a logged-in Infisical page")
				}
				req.bearer = token
				continue
			case strings.EqualFold(name, "Host"):
				continue
			case strings.EqualFold(name, "Accept-Encoding"):
				// Let net/http negotiate and decompress the response itself.
				continue
			case strings.EqualFold(name, "Cookie"):
				if value != "" {
					cookies = append(cookies, value)
				}
				continue
			}
			req.headers.Add(name, value)
		case "-b", "--cookie":
			i++
			if i >= len(words) {
				return curlRequest{}, usageError("missing cookie value")
			}
			if words[i] == "" {
				continue
			}
			if !strings.Contains(words[i], "=") {
				return curlRequest{}, usageError("cookie file paths are not supported; paste the cookie value instead")
			}
			cookies = append(cookies, words[i])
		case "-X", "--request":
			i++
			if i >= len(words) {
				return curlRequest{}, usageError("missing method value")
			}
			method = words[i]
		case "-A", "--user-agent", "-e", "--referer":
			i++
			if i >= len(words) {
				return curlRequest{}, usageError("missing value for %s", words[i-1])
			}
		case "-k", "--insecure":
			return curlRequest{}, usageError("TLS options in the copied cURL are not supported")
		case "--compressed", "-s", "--silent", "-S", "--show-error", "-i", "--include", "-L", "--location", "-g", "--globoff":
		case "--url":
			i++
			if i >= len(words) {
				return curlRequest{}, usageError("missing URL value")
			}
			rawURL = words[i]
		case "-d", "--data", "--data-raw", "--data-binary", "--data-ascii", "--data-urlencode", "--json":
			return curlRequest{}, usageError("%s sends a request body; copy a GET request instead", words[i])
		case "-F", "--form", "--form-string", "-T", "--upload-file":
			return curlRequest{}, usageError("%s sends a request body; copy a GET request instead", words[i])
		default:
			if strings.HasPrefix(words[i], "http://") || strings.HasPrefix(words[i], "https://") {
				rawURL = words[i]
			}
		}
	}

	if rawURL == "" {
		return curlRequest{}, usageError("cURL command does not contain an HTTP URL")
	}
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet {
		return curlRequest{}, usageError("only GET requests are allowed; this cURL uses %s", method)
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return curlRequest{}, usageError("parse cURL URL: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return curlRequest{}, usageError("cURL URL must use http or https")
	}
	if u.Host == "" {
		return curlRequest{}, usageError("cURL URL has no host")
	}
	req.origin = &url.URL{Scheme: u.Scheme, Host: u.Host}

	if len(cookies) > 0 {
		cookie := strings.Join(cookies, "; ")
		req.headers.Set("Cookie", cookie)
		if rt := cookieValue(cookie, "refreshToken"); rt != "" {
			req.refresh = rt
		}
	}
	return req, nil
}

func bearerToken(header string) (string, bool) {
	const prefix = "bearer "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		part = strings.TrimSpace(part)
		key, value, ok := strings.Cut(part, "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// ErrUsage marks errors that should exit 2: bad flags, missing input, or a
// cURL this tool will not run.
var ErrUsage = errors.New("usage")

// shellWords splits a pasted shell command, honoring single and double quotes,
// backslash escapes and line continuations.
func shellWords(input string) ([]string, error) {
	var words []string
	var current strings.Builder
	var quote rune
	escaped := false
	active := false
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if escaped {
			if r == '\n' {
				escaped = false
				continue
			}
			current.WriteRune(r)
			escaped = false
			active = true
			continue
		}
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				current.WriteRune(r)
			}
			active = true
			continue
		}
		if quote == '"' {
			switch r {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			default:
				current.WriteRune(r)
			}
			active = true
			continue
		}
		switch {
		case r == '\\':
			escaped = true
			active = true
		case r == '$' && i+1 < len(runes) && runes[i+1] == '\'':
			i += 2 // consume $'
			for i < len(runes) && runes[i] != '\'' {
				if runes[i] == '\\' && i+1 < len(runes) {
					if runes[i+1] == '\n' {
						i += 2
						continue
					}
					i++
					switch runes[i] {
					case 'n':
						current.WriteRune('\n')
					case 't':
						current.WriteRune('\t')
					case 'r':
						current.WriteRune('\r')
					case '\\':
						current.WriteRune('\\')
					case '\'':
						current.WriteRune('\'')
					case '"':
						current.WriteRune('"')
					default:
						current.WriteRune('\\')
						current.WriteRune(runes[i])
					}
					i++
					continue
				}
				current.WriteRune(runes[i])
				i++
			}
			if i >= len(runes) {
				return nil, errors.New("unterminated quote")
			}
			active = true
		case r == '\'' || r == '"':
			quote = r
			active = true
		case unicode.IsSpace(r):
			if active {
				words = append(words, current.String())
				current.Reset()
				active = false
			}
		default:
			current.WriteRune(r)
			active = true
		}
	}
	if escaped {
		return nil, errors.New("unfinished escape sequence")
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if active {
		words = append(words, current.String())
	}
	return words, nil
}
