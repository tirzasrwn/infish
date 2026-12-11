package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"infish/internal/infisical"
	"infish/internal/store"
	"infish/internal/ui"
)

const usageLine = "usage: infish <service> [KEY] [--export] [--table] [--no-values] | infish ui [--addr ADDR] [--no-open]"

const helpText = `infish — read-only Infisical secrets, one bound service per name

READ-ONLY BY DESIGN
  A service is a cURL copied from the Infisical web UI with a target bound in
  "infish ui": project, environment and secret path. The CLI reads only that
  target, only through GET requests on the same host. You do not name projects,
  environments or folders here; ask the human to bind or change them in the UI.
  Create, update and delete secrets in the Infisical web UI.
  Accident prevention, not a permission boundary: the copied session carries the
  human account's privileges. Masked keys still have their values hidden from
  this CLI.

WHY NOTHING ELSE
  Only the service name and keys are visible here. "infish ui" is the human's
  tool for projects, environments, folders and masking, so an agent never needs
  or gets that vocabulary.

COMMANDS
  infish <service>                 all secrets of the bound target
  infish <service> <KEY>           one value, plain text
  infish <service> --export        dotenv lines of the bound target
  infish ui                        loopback-only editor: cURLs, targets, masking

FLAGS
  --table        aligned columns instead of JSON (list only)
  --no-values    keys and metadata only (list only)
  --export       dotenv output instead of the list
  --addr ADDR    ui bind address, default 127.0.0.1:0 (loopback only)
  --no-open      ui: print the URL without opening a browser
  -h, --help     this text

OUTPUT
  JSON by default for a list, so an agent can parse it. A single KEY prints the
  value plus a newline. Values of keys the human marked as masked are rendered
  as prefix****suffix with the middle replaced one-for-one by asterisks, so the
  masked text keeps the value's length. Short values keep a smaller prefix and
  suffix. Export writes the same masked form.
  With INFISH_AUDIT=1, one JSON audit line per read also goes to stderr:
  service, status, ms — never a project, environment, path, token or value.
  Off by default, so a read prints just its value.

EXIT CODES
  0  success
  1  API, network, TLS, corrupt response or unknown key
  2  usage error (no service, extra arguments, unbound or unknown service,
     bad flag, conflicting flags)

EXAMPLES
  infish my-api
  infish my-api DATABASE_URL
  infish my-api --table
  infish my-api --export > /tmp/.env
  infish ui                       # the human binds targets and masks keys

NOTES FOR AGENTS
  Parse the JSON list; a single KEY returns plain text. Never try another
  project, environment or folder, never run "infish ui" to read values behind a
  masked key, and never print a full cURL or token.

More: README.md, skills/infish/SKILL.md, docs/superpowers/specs/.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type options struct {
	service  string
	key      string
	ui       bool
	export   bool
	table    bool
	noValues bool
	noOpen   bool
	help     bool
	addr     string
}

var dotenvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

func run(argv []string, stdout, stderr io.Writer) int {
	o, err := parseArgs(argv)
	if err != nil {
		return usageFail(stderr, err)
	}
	if o.help {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if o.ui {
		addr := o.addr
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		if err := ui.Serve(ui.Options{Addr: addr, NoOpen: o.noOpen, Dir: store.New("").Dir}); err != nil {
			fmt.Fprintln(stderr, "infish:", err)
			return 1
		}
		return 0
	}
	if o.service == "" {
		return usageFail(stderr, errors.New("missing service name"))
	}
	if o.export && o.key != "" {
		return usageFail(stderr, errors.New("--export takes no KEY"))
	}
	if o.noValues && (o.key != "" || o.export) {
		return usageFail(stderr, errors.New("--no-values is for the list only"))
	}

	st := store.New("")
	cfg, err := st.ReadConfig(o.service)
	if err != nil {
		return usageFail(stderr, fmt.Errorf("service %q: %v", o.service, err))
	}
	if !cfg.Bound() {
		return usageFail(stderr, fmt.Errorf("service %q has no target; ask the human to bind it in \"infish ui\"", o.service))
	}
	curlText, err := st.Read(o.service)
	if err != nil {
		return usageFail(stderr, fmt.Errorf("service %q: %v; ask the human to add it in \"infish ui\"", o.service, err))
	}
	client, err := infisical.New(curlText)
	if err != nil {
		return fail(stderr, err)
	}

	start := time.Now()
	if auditEnabled() {
		defer func() {
			_ = infisical.WriteAudit(stderr, infisical.AuditLine{
				Cmd:     "read",
				Service: o.service,
				Status:  client.Status,
				MS:      time.Since(start).Milliseconds(),
			})
		}()
	}

	items, err := client.Secrets(context.Background(), cfg.Project, cfg.Environment, cfg.PathOrRoot(), infisical.SecretOptions{Values: !o.noValues})
	if err != nil {
		return fail(stderr, err)
	}
	maskValues(items, cfg, o.noValues)

	switch {
	case o.export:
		return printDotenv(stderr, stdout, items)
	case o.key != "":
		for _, s := range items {
			if s.Key == o.key {
				fmt.Fprintln(stdout, s.Value)
				return 0
			}
		}
		fmt.Fprintln(stderr, "infish:", infisical.ErrNotFound)
		return 1
	case o.table:
		return printSecretsTable(stderr, stdout, items, o.noValues)
	default:
		return printJSON(stderr, stdout, items)
	}
}

// auditEnabled reports whether the one-line JSON audit goes to stderr. It is
// off by default so a read prints only its value; set INFISH_AUDIT=1 to opt in.
func auditEnabled() bool {
	return os.Getenv("INFISH_AUDIT") == "1"
}

func parseArgs(argv []string) (options, error) {
	o := options{}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			for _, a := range argv[i+1:] {
				if err := addPositional(&o, a); err != nil {
					return o, err
				}
			}
			break
		}
		name, value, inline := strings.Cut(arg, "=")
		noValue := func() error {
			if inline {
				return fmt.Errorf("%s takes no value", name)
			}
			return nil
		}
		switch name {
		case "-h", "--help":
			o.help = true
		case "--table":
			if err := noValue(); err != nil {
				return o, err
			}
			o.table = true
		case "--no-values":
			if err := noValue(); err != nil {
				return o, err
			}
			o.noValues = true
		case "--export":
			if err := noValue(); err != nil {
				return o, err
			}
			o.export = true
		case "--no-open":
			if err := noValue(); err != nil {
				return o, err
			}
			o.noOpen = true
		case "--addr":
			v := value
			if !inline {
				if i+1 >= len(argv) {
					return o, fmt.Errorf("%s needs a value", name)
				}
				i++
				v = argv[i]
			}
			o.addr = v
		default:
			if strings.HasPrefix(arg, "-") && arg != "-" {
				return o, fmt.Errorf("unknown flag %q", arg)
			}
			if err := addPositional(&o, arg); err != nil {
				return o, err
			}
		}
	}
	return o, nil
}

func addPositional(o *options, arg string) error {
	switch {
	case o.ui:
		return fmt.Errorf("ui takes no arguments")
	case o.service == "" && arg == "ui":
		o.ui = true
	case o.service == "":
		o.service = arg
	case o.key == "":
		o.key = arg
	default:
		return fmt.Errorf("too many arguments: %q", arg)
	}
	return nil
}

// maskValues replaces values of keys the service marks as masked. With
// --no-values the values are already empty and stay that way.
func maskValues(items []infisical.Secret, cfg store.Config, noValues bool) {
	if noValues {
		return
	}
	for i := range items {
		if cfg.Masked(items[i].Key) {
			items[i].Value = maskValue(items[i].Value)
		}
	}
}

// maskValue keeps a short prefix and suffix and replaces the middle with the
// same number of asterisks as the hidden characters, so the masked text has the
// same length as the value without showing the middle.
func maskValue(v string) string {
	r := []rune(v)
	n := len(r)
	switch {
	case n == 0:
		return ""
	case n <= 4:
		return strings.Repeat("*", n)
	case n <= 8:
		return string(r[:1]) + strings.Repeat("*", n-2) + string(r[n-1:])
	default:
		return string(r[:4]) + strings.Repeat("*", n-8) + string(r[n-4:])
	}
}

func printDotenv(stderr, stdout io.Writer, items []infisical.Secret) int {
	var b strings.Builder
	for _, s := range items {
		if !dotenvKey.MatchString(s.Key) {
			fmt.Fprintf(stderr, "infish: secret key %q cannot be exported as dotenv\n", s.Key)
			return 1
		}
		b.WriteString(s.Key)
		b.WriteByte('=')
		b.WriteString(dotenvValue(s.Value))
		b.WriteByte('\n')
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		fmt.Fprintln(stderr, "infish:", err)
		return 1
	}
	return 0
}

func printJSON(stderr, stdout io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(stderr, "infish:", err)
		return 1
	}
	return 0
}

func printSecretsTable(stderr, stdout io.Writer, items []infisical.Secret, noValues bool) int {
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	if noValues {
		fmt.Fprintln(tw, "KEY\tTYPE")
		for _, s := range items {
			fmt.Fprintf(tw, "%s\t%s\n", s.Key, s.Type)
		}
	} else {
		fmt.Fprintln(tw, "KEY\tTYPE\tVALUE")
		for _, s := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Key, s.Type, s.Value)
		}
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintln(stderr, "infish:", err)
		return 1
	}
	return 0
}

func dotenvValue(v string) string {
	if v != "" && dotenvSafe(v) {
		return v
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func dotenvSafe(v string) bool {
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("_./:@%+,=-", r):
		default:
			return false
		}
	}
	return true
}

func fail(stderr io.Writer, err error) int {
	if errors.Is(err, infisical.ErrUsage) || errors.Is(err, infisical.ErrRefused) || errors.Is(err, store.ErrName) {
		return usageFail(stderr, err)
	}
	fmt.Fprintln(stderr, "infish:", err)
	return 1
}

func usageFail(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "infish:", strings.TrimPrefix(err.Error(), "usage: "))
	fmt.Fprintln(stderr, usageLine)
	return 2
}
