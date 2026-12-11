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
		fmt.Fprintln(stdout, usageLine)
		return 0
	}
	if len(o.args) == 0 {
		return usageFail(stderr, errors.New("missing command"))
	}

	cmd := o.args[0]
	if cmd == "ui" {
		if len(o.args) != 1 {
			return usageFail(stderr, errors.New("ui takes no arguments"))
		}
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

	spec, ok := commands[cmd]
	if !ok {
		return usageFail(stderr, fmt.Errorf("unknown command %q", cmd))
	}
	if n := len(o.args) - 1; n < spec.min || n > spec.max {
		return usageFail(stderr, fmt.Errorf("%s: wrong number of arguments", cmd))
	}

	text, err := inputText(o, stdin, piped)
	if err != nil {
		return fail(stderr, err)
	}
	client, err := infisical.New(text)
	if err != nil {
		return fail(stderr, err)
	}
	return execute(cmd, o.args[1:], o, client, stdout, stderr)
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
			o.path = v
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

func inputText(o options, stdin io.Reader, piped bool) (string, error) {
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
		text, err := store.New("").Read(o.service)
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

func execute(cmd string, args []string, o options, client *infisical.Client, stdout, stderr io.Writer) int {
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
		if o.table {
			return printSecretsTable(stderr, stdout, items, o.noValues)
		}
		return printJSON(stderr, stdout, items)
	case "get":
		items, err := client.Secrets(ctx, project, env, path, secretOpts)
		if err != nil {
			return fail(stderr, err)
		}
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
