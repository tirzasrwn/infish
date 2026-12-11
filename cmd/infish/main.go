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

const usageLine = "usage: infish [--curl TEXT | --curl-file PATH | -s NAME] projects | envs <project> | folders <project> <env> [--path P] | secrets <project> <env> [--path P] [--no-values] [--recursive] | get <project> <env> KEY [--path P] | export <project> <env> [--path P] | ui [--addr ADDR] [--no-open]"

const helpText = `infish — read-only Infisical secrets from a cURL copied out of the web UI

READ-ONLY BY DESIGN
  Replays your logged-in Infisical browser session against a fixed allowlist of
  GET endpoints on the same host, and nothing else. The only other request is
  POST /api/v1/auth/token, which exchanges a refreshToken cookie for an access
  token. Create, update and delete secrets in the Infisical web UI.
  Accident prevention, not a permission boundary: the copied session carries
  your account's privileges. Use a Viewer account if that matters.
  The bearer token, cookies and refreshToken are never printed or logged.

INPUT — one of these, in this precedence order
  --curl TEXT          inline cURL command
  --curl-file PATH     cURL saved in a file
  -s, --service NAME   stored curls/infish/NAME.curl (see "infish ui")
  stdin                a piped cURL: xclip -selection clipboard -o | infish ...

  In the browser: DevTools -> Network -> a GET /api/... request ->
  Copy as cURL. A cURL with only the refreshToken cookie works too.

COMMANDS
  projects                          list projects: [{id,name,slug}]
  envs <project>                    environments of a project: [{name,slug}]
  folders <project> <env>           folders at --path: [{name,path}]
  secrets <project> <env>           secrets with values, sorted by key
  get <project> <env> KEY           one secret by key
  export <project> <env>            dotenv lines (KEY=value) to stdout
  ui                                loopback-only editor for curls/infish/

  <project> is a project ID or slug. <env> is an environment slug such as
  dev, staging or prod. Run "projects" and "envs" first when unsure.

  With -s NAME, a service saved with a bound target in "infish ui" supplies
  defaults. folders, secrets and export fill the project and environment when
  you give no positionals; envs fills the project when you give none; get fills
  the project and environment when you give only KEY. --path uses the bound path
  unless you pass --path. Explicit arguments always win. Partial targets are not
  shorthand: "secrets prod" is a usage error, not environment prod.

FLAGS (may appear anywhere)
  --path PATH     secret/folder path, default /
  --recursive     include subfolders (secrets/export)
  --no-values     keys and metadata only, no secret values (secrets)
  --table         aligned columns for humans instead of JSON
  -h, --help      this text
  --addr ADDR     ui bind address, default 127.0.0.1:0 (loopback only)
  --no-open       ui: print the URL without opening a browser

OUTPUT
  JSON by default, so an agent can parse it. One JSON audit line per API call
  goes to stderr: cmd, project, env, path, status, ms — never a token or value.
  Secret values are only in stdout, and only when the command asks for them.
  Keys marked as masked for the chosen service are shown as sk-a***wxyz or ***
  in secrets, get and export; --no-values still hides values entirely.

EXIT CODES
  0  success
  1  API, network, TLS or runtime error (401/403, bad response, secret missing)
  2  usage error (no or invalid cURL, bad flag, wrong arguments)

EXAMPLES
  # human, one-off
  xclip -selection clipboard -o | infish projects
  xclip -selection clipboard -o | infish secrets billing prod --table
  xclip -selection clipboard -o | infish get billing prod DATABASE_URL

  # stored sessions
  infish ui                       # human pastes/refreshes curls/infish/NAME.curl
  infish -s api envs billing
  infish -s api secrets billing prod --no-values
  infish -s api get DB_HOST       # target and path from the service config

  # agent
  infish -s api envs billing
  infish --curl-file /tmp/req.curl get billing prod STRIPE_KEY

NOTES FOR AGENTS
  Parse the JSON output; use --table only when showing a human. Ask for a
  service name instead of reading curls/infish/ (live credentials). Never attempt
  writes, never print the cURL or token, and fetch only the keys the task needs.

More: README.md, skills/infish/SKILL.md, docs/superpowers/specs/.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, stdinIsPipe(os.Stdin)))
}

func stdinIsPipe(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice == 0
}

type options struct {
	curl      string
	curlFile  string
	service   string
	path      string
	pathSet   bool
	addr      string
	table     bool
	noValues  bool
	recursive bool
	noOpen    bool
	help      bool
	args      []string
}

type commandSpec struct {
	min, max int
}

var dotenvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

var commands = map[string]commandSpec{
	"projects": {0, 0},
	"envs":     {1, 1},
	"folders":  {2, 2},
	"secrets":  {2, 2},
	"get":      {3, 3},
	"export":   {2, 2},
}

func run(argv []string, stdin io.Reader, stdout, stderr io.Writer, piped bool) int {
	o, err := parseArgs(argv)
	if err != nil {
		return usageFail(stderr, err)
	}
	if o.help || (len(o.args) > 0 && o.args[0] == "help") {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if len(o.args) == 0 {
		return usageFail(stderr, errors.New("missing command"))
	}

	cmd := o.args[0]
	st := store.New("")
	if cmd == "ui" {
		if len(o.args) != 1 {
			return usageFail(stderr, errors.New("ui takes no arguments"))
		}
		addr := o.addr
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		if err := ui.Serve(ui.Options{Addr: addr, NoOpen: o.noOpen, Dir: st.Dir}); err != nil {
			fmt.Fprintln(stderr, "infish:", err)
			return 1
		}
		return 0
	}

	spec, ok := commands[cmd]
	if !ok {
		return usageFail(stderr, fmt.Errorf("unknown command %q", cmd))
	}

	// A stored service may carry a bound target; --curl and --curl-file have no
	// config to read.
	var cfg store.Config
	stored := o.service != "" && o.curl == "" && o.curlFile == ""
	if stored && configNeeded(cmd, len(o.args)-1) {
		cfg, err = st.ReadConfig(o.service)
		if err != nil {
			return fail(stderr, err)
		}
		o.args = append([]string{cmd}, fillArgs(cmd, o.args[1:], cfg)...)
	}

	if n := len(o.args) - 1; n < spec.min || n > spec.max {
		err := fmt.Errorf("%s: wrong number of arguments", cmd)
		if stored && !cfg.Bound() && configNeeded(cmd, n) {
			err = fmt.Errorf("%s; no stored service or no bound target — run \"infish ui\" to set one, or pass the arguments", err)
		}
		return usageFail(stderr, err)
	}

	text, err := inputText(o, stdin, piped, st)
	if err != nil {
		return fail(stderr, err)
	}
	client, err := infisical.New(text)
	if err != nil {
		return fail(stderr, err)
	}
	return execute(cmd, o.args[1:], o, cfg, client, stdout, stderr)
}

// configNeeded reports whether cmd reads the service config. projects never
// does, and envs only needs it to fill an omitted project.
func configNeeded(cmd string, positionals int) bool {
	switch cmd {
	case "folders", "secrets", "get", "export":
		return true
	case "envs":
		return positionals == 0
	}
	return false
}

// fillArgs replaces omitted positionals with the target bound to a stored
// service. Explicit arguments always win, and partial targets are not filled.
func fillArgs(cmd string, args []string, cfg store.Config) []string {
	if !cfg.Bound() {
		return args
	}
	switch cmd {
	case "envs":
		if len(args) == 0 {
			return []string{cfg.Project}
		}
	case "folders", "secrets", "export":
		if len(args) == 0 {
			return []string{cfg.Project, cfg.Environment}
		}
	case "get":
		if len(args) == 1 {
			return []string{cfg.Project, cfg.Environment, args[0]}
		}
	}
	return args
}

func parseArgs(argv []string) (options, error) {
	o := options{path: "/"}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			o.args = append(o.args, argv[i+1:]...)
			return o, nil
		}
		name, value, inline := strings.Cut(arg, "=")
		takeValue := func() (string, error) {
			if inline {
				return value, nil
			}
			if i+1 >= len(argv) {
				return "", fmt.Errorf("%s needs a value", name)
			}
			i++
			return argv[i], nil
		}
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
		case "--recursive":
			if err := noValue(); err != nil {
				return o, err
			}
			o.recursive = true
		case "--no-open":
			if err := noValue(); err != nil {
				return o, err
			}
			o.noOpen = true
		case "--curl":
			v, err := takeValue()
			if err != nil {
				return o, err
			}
			o.curl = v
		case "--curl-file":
			v, err := takeValue()
			if err != nil {
				return o, err
			}
			o.curlFile = v
		case "-s", "--service":
			v, err := takeValue()
			if err != nil {
				return o, err
			}
			o.service = v
		case "--path":
			v, err := takeValue()
			if err != nil {
				return o, err
			}
			if v == "" {
				return o, fmt.Errorf("%s needs a non-empty value", name)
			}
			o.path = v
			o.pathSet = true
		case "--addr":
			v, err := takeValue()
			if err != nil {
				return o, err
			}
			o.addr = v
		default:
			if strings.HasPrefix(arg, "-") && arg != "-" {
				return o, fmt.Errorf("unknown flag %q", arg)
			}
			o.args = append(o.args, arg)
		}
	}
	return o, nil
}

func inputText(o options, stdin io.Reader, piped bool, st *store.Store) (string, error) {
	switch {
	case o.curl != "":
		return o.curl, nil
	case o.curlFile != "":
		b, err := os.ReadFile(o.curlFile)
		if err != nil {
			return "", fmt.Errorf("%w: read --curl-file: %v", infisical.ErrUsage, err)
		}
		return string(b), nil
	case o.service != "":
		text, err := st.Read(o.service)
		if err != nil {
			return "", fmt.Errorf("%w: %v", infisical.ErrUsage, err)
		}
		return text, nil
	case piped:
		b, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return string(b), nil
	}
	return "", fmt.Errorf("%w: no cURL input; use --curl, --curl-file, -s NAME, or pipe a copied cURL", infisical.ErrUsage)
}

func execute(cmd string, args []string, o options, cfg store.Config, client *infisical.Client, stdout, stderr io.Writer) int {
	ctx := context.Background()
	project, env, path := "", "", ""
	if len(args) > 0 {
		project = args[0]
	}
	if len(args) > 1 {
		env = args[1]
	}
	switch cmd {
	case "folders", "secrets", "get", "export":
		path = o.path
		if !o.pathSet && cfg.Bound() {
			path = cfg.PathOrRoot()
		}
	}

	start := time.Now()
	defer func() {
		_ = infisical.WriteAudit(stderr, infisical.AuditLine{
			Cmd:     cmd,
			Project: project,
			Env:     env,
			Path:    path,
			Status:  client.Status,
			MS:      time.Since(start).Milliseconds(),
		})
	}()

	secretOpts := infisical.SecretOptions{Values: !o.noValues, Recursive: o.recursive}

	switch cmd {
	case "projects":
		items, err := client.Projects(ctx)
		if err != nil {
			return fail(stderr, err)
		}
		if o.table {
			tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tSLUG")
			for _, p := range items {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", p.ID, p.Name, p.Slug)
			}
			return flush(stderr, tw)
		}
		return printJSON(stderr, stdout, items)
	case "envs":
		items, err := client.Environments(ctx, project)
		if err != nil {
			return fail(stderr, err)
		}
		if o.table {
			tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tSLUG")
			for _, e := range items {
				fmt.Fprintf(tw, "%s\t%s\n", e.Name, e.Slug)
			}
			return flush(stderr, tw)
		}
		return printJSON(stderr, stdout, items)
	case "folders":
		items, err := client.Folders(ctx, project, env, path)
		if err != nil {
			return fail(stderr, err)
		}
		if o.table {
			tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tPATH")
			for _, f := range items {
				fmt.Fprintf(tw, "%s\t%s\n", f.Name, f.Path)
			}
			return flush(stderr, tw)
		}
		return printJSON(stderr, stdout, items)
	case "secrets":
		items, err := client.Secrets(ctx, project, env, path, secretOpts)
		if err != nil {
			return fail(stderr, err)
		}
		maskValues(items, cfg, o.noValues)
		if o.table {
			return printSecretsTable(stderr, stdout, items, o.noValues)
		}
		return printJSON(stderr, stdout, items)
	case "get":
		items, err := client.Secrets(ctx, project, env, path, secretOpts)
		if err != nil {
			return fail(stderr, err)
		}
		maskValues(items, cfg, o.noValues)
		for _, s := range items {
			if s.Key == args[2] {
				if o.table {
					return printSecretsTable(stderr, stdout, []infisical.Secret{s}, o.noValues)
				}
				return printJSON(stderr, stdout, s)
			}
		}
		fmt.Fprintln(stderr, "infish:", infisical.ErrNotFound)
		return 1
	case "export":
		items, err := client.Secrets(ctx, project, env, path, secretOpts)
		if err != nil {
			return fail(stderr, err)
		}
		maskValues(items, cfg, o.noValues)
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
	return usageFail(stderr, fmt.Errorf("unknown command %q", cmd))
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

// maskValue keeps the first and last four characters of a long value and hides
// the rest without revealing its length. Short values are fully hidden.
func maskValue(v string) string {
	r := []rune(v)
	if len(r) <= 8 {
		return "***"
	}
	return string(r[:4]) + "***" + string(r[len(r)-4:])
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
		fmt.Fprintln(tw, "KEY\tTYPE\tPATH")
		for _, s := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Key, s.Type, s.Path)
		}
	} else {
		fmt.Fprintln(tw, "KEY\tTYPE\tPATH\tVALUE")
		for _, s := range items {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Key, s.Type, s.Path, s.Value)
		}
	}
	return flush(stderr, tw)
}

func flush(stderr io.Writer, tw *tabwriter.Writer) int {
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
