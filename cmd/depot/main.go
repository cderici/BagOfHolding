// Command depot is Depot's server and its admin tool.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cderici/depot/internal/admin"
	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/config"
	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/server"
	"github.com/cderici/depot/internal/store"
)

const usage = `usage: depot <command>

commands:
  serve                             answer HTTP requests on DEPOT_LISTEN until stopped
  admin enroll --name NAME          print a one-time link that registers a passkey for the user NAME
  admin passkey list                list the passkeys
  admin passkey delete ID           delete a passkey (an id prefix works) and end its sessions
  admin sessions revoke             end every session
  admin import [--dry-run] FILE     import the items of a CSV file into a database without
                                    items ("-" reads standard input); --dry-run only checks
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run executes one command and returns the process exit code: 0 on
// success, 1 on an error, 2 on a malformed command line.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "serve":
		if len(args) != 1 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = serveCmd(ctx, getenv, stderr)
	case "admin":
		var usageErr bool
		usageErr, err = adminCmd(ctx, args[1:], getenv, stdin, stdout, stderr)
		if usageErr {
			fmt.Fprint(stderr, usage)
			return 2
		}
	default:
		fmt.Fprintf(stderr, "depot: unknown command %q\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "depot: %v\n", err)
		return 1
	}
	return 0
}

// adminCmd runs "depot admin ...". usageErr reports a malformed command
// line.
func adminCmd(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) (usageErr bool, err error) {
	cmd := strings.Join(args[:min(len(args), 2)], " ")
	var rest []string
	switch {
	case len(args) >= 1 && (args[0] == "enroll" || args[0] == "import"):
		cmd, rest = args[0], args[1:]
	case cmd == "passkey list" || cmd == "passkey delete" || cmd == "sessions revoke":
		rest = args[2:]
	default:
		return true, nil
	}
	// Each command declares only its own flags.
	fs := flag.NewFlagSet("depot admin "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var name *string
	var dryRun *bool
	switch cmd {
	case "enroll":
		name = fs.String("name", "", "the user's name")
	case "import":
		dryRun = fs.Bool("dry-run", false, "only check the file and print what it would import")
	}
	if err := fs.Parse(rest); err != nil {
		return true, nil
	}
	wantArgs := map[string]int{"enroll": 0, "passkey list": 0, "passkey delete": 1, "sessions revoke": 0, "import": 1}[cmd]
	if fs.NArg() != wantArgs || (cmd == "enroll" && !isSet(fs, "name")) {
		return true, nil
	}

	if cmd == "import" {
		return false, importCmd(ctx, getenv, fs.Arg(0), *dryRun, stdin, stdout)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return false, err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return false, err
	}
	defer st.Close()
	authSvc, err := auth.New(st.Auth(), clock.Real{}, auth.DefaultConfig(cfg.RPID, cfg.Origin, cfg.Title))
	if err != nil {
		return false, err
	}
	switch cmd {
	case "enroll":
		link := func(token string) string { return server.EnrollLink(cfg.Origin, token) }
		return false, admin.Enroll(ctx, authSvc, link, *name, stdout)
	case "passkey list":
		return false, admin.PasskeyList(ctx, authSvc, stdout)
	case "passkey delete":
		return false, admin.PasskeyDelete(ctx, authSvc, fs.Arg(0), stdout)
	default: // "sessions revoke"
		return false, admin.SessionsRevoke(ctx, authSvc, stdout)
	}
}

// importCmd runs "depot admin import". The file "-" is standard input. A
// dry run needs neither the configuration nor the database.
func importCmd(ctx context.Context, getenv func(string) string, file string, dryRun bool, stdin io.Reader, stdout io.Writer) error {
	in := stdin
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	if dryRun {
		return admin.Import(ctx, nil, in, true, stdout)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	return admin.Import(ctx, items.NewService(st, clock.Real{}), in, false, stdout)
}

// openStore opens the database, applying the migrations it doesn't have.
func openStore(ctx context.Context, cfg config.Config) (*store.Store, error) {
	url, err := config.ReadDatabaseURL(cfg.DatabaseURLFile)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, url)
}

// isSet reports whether the command line gave the flag.
func isSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
