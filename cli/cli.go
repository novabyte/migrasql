// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/novabyte/migrasql"
	"github.com/novabyte/migrasql/pgcheck"
)

// Exit statuses returned by Run.
const (
	// ExitOK means the command succeeded.
	ExitOK = 0
	// ExitError means the command failed.
	ExitError = 1
	// ExitUsage means the command line was invalid.
	ExitUsage = 2
)

// defaultURLEnv is the environment variable which holds the database URL.
const defaultURLEnv = "DATABASE_URL"

// libraryPath is the module path of the migrasql library.
const libraryPath = "github.com/novabyte/migrasql"

// Options configures Run and Main. The zero value reads migrations from the
// directory named by -dir and opens the database with sql.Open.
//
// To run a program's own migrations against its own database, for example as
// the "migrate" subcommand of an application server, set Migrator to the
// Migrator the program uses, and either set its DB or set OpenDB. Then the
// commands use the program's database, migrations and settings, and leave
// out the flags which would choose another database or change a setting the
// program made.
type Options struct {
	// Migrator, if set, is the template for the Migrator which commands
	// use. Its fields are copied, never changed:
	//   - DB, if set, is the program's database, which the command never
	//     closes. The command line can't choose another, so -url, -url-env
	//     and -driver are left out.
	//   - Source, if set, provides the migrations instead of the directory
	//     named by -dir, for example migrations embedded in the program
	//     with an embed.FS and migrasql.FSMigrationSource. The new command
	//     still writes files to -dir, which must then exist, and other
	//     commands reject -dir.
	//   - Table, Schema and Lock, if set, are used as they are, and -table,
	//     -schema and -lock are left out. A nil Lock leaves -lock to choose
	//     the lock, auto by default, which uses migrasql.AutoLock with the
	//     program's database.
	//   - The Allow fields and RejectChanged are the defaults of their
	//     flags.
	//   - OnEvent is called as well as the command's own progress output.
	//   - ReuseConnection is kept.
	Migrator *migrasql.Migrator
	// Dir is the default of -dir: the directory which the new command
	// writes to and, without Migrator.Source, the one migrations are read
	// from. Empty means "migrations". Set it to the directory a program
	// embeds, so new adds files where the program finds them.
	Dir string
	// Open, if set, opens the database instead of sql.Open. It receives
	// the database/sql driver name and data source name chosen from the
	// database URL and the -driver flag. The command closes the database
	// it returns when it ends.
	Open func(ctx context.Context, driver, dsn string) (*sql.DB, error)
	// OpenDB, if set, opens the program's database, for a program which
	// doesn't have it open already in Migrator.DB. A command calls it
	// only when it needs a database, after the command line is parsed, so
	// it can use the values of Flags, and closes the database it returns
	// when it ends. Help, new, validate and version never call it. As
	// with Migrator.DB, -url, -url-env and -driver are left out. It is not
	// called when Migrator.DB is set.
	OpenDB func(ctx context.Context) (*sql.DB, error)
	// Flags, if set, registers the program's own flags on fs, such as the
	// ones which choose its configuration or the database OpenDB opens.
	// Every command accepts them, before or after its name, and help lists
	// them with the global flags. The flag package panics if one has the
	// name of a flag of the tool.
	Flags func(fs *flag.FlagSet)
	// Args are the arguments which Main runs with, without the program
	// name. Nil means os.Args[1:]. Set it to run the tool as a subcommand,
	// such as to os.Args[2:] for "app migrate up". Run ignores it.
	Args []string
	// Name is the program name shown in help. Empty means "migrasql".
	Name string
	// Version is printed by the version command. Empty means the version
	// of the migrasql module from the program's build information.
	Version string
	// Stdout receives command output, text progress and the output of the
	// help command. Nil means os.Stdout.
	Stdout io.Writer
	// Stderr receives errors, warnings, waits for the lock, JSON progress,
	// and usage for -h or an invalid command line. Nil means os.Stderr.
	Stderr io.Writer

	// now returns the current time, for tests. Nil means time.Now.
	now func() time.Time
}

// Main runs the command line tool with the program's arguments and exits
// with its status. An interrupt or termination signal cancels the running
// command, which still releases the migration lock before exiting, and a
// second signal ends the program at once. If the command fails after a
// signal, the status is 128 plus the signal number, such as 130 for an
// interrupt, as shells report for a program which a signal ended.
func Main(opts Options) {
	args := opts.Args
	if args == nil {
		args = os.Args[1:]
	}
	ctx, stop := notifyContext(context.Background())
	code := Run(ctx, args, opts)
	os.Exit(exitStatus(code, stop()))
}

// notifyContext returns a context which an interrupt or termination signal
// cancels, and a function which stops watching for signals and returns the
// signal which arrived, or nil.
func notifyContext(parent context.Context) (context.Context, func() os.Signal) {
	ctx, cancel := context.WithCancel(parent)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	var received os.Signal
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case received = <-signals:
			// The command can take up to the library's unlock timeout
			// to stop, so a second signal gets the default handling,
			// which ends the program at once.
			signal.Reset(os.Interrupt, syscall.SIGTERM)
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() os.Signal {
		signal.Stop(signals)
		cancel()
		<-done
		return received
	}
}

// exitStatus returns the status to exit with when Run returned code and
// sig, if not nil, canceled the command.
func exitStatus(code int, sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok && code != ExitOK {
		return 128 + int(s)
	}
	return code
}

type config struct {
	url             string
	urlEnv          string
	driver          string
	dir             string
	table           string
	schema          string
	lock            string
	timeout         time.Duration
	allowOutOfOrder bool
	allowMissing    bool
	allowNoDown     bool
	rejectChanged   bool
	verbose         bool
	logFormat       string
}

type runner struct {
	opts Options
	cfg  config
	// program holds the flags of Options.Flags, which every FlagSet
	// shares.
	program *flag.FlagSet
	set     map[string]bool // flags given on the command line
	name    string
	stdout  io.Writer
	stderr  io.Writer
	now     func() time.Time
}

type command struct {
	name    string
	args    string
	summary string
	// setup registers the command's flags and returns the function which
	// runs it with the remaining arguments.
	setup func(r *runner, fs *flag.FlagSet) func(ctx context.Context, args []string) error
}

// usageError is an error in how a command was called, which is reported
// with the command's help.
type usageError struct {
	msg string
}

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

func commands() []command {
	return []command{
		{name: "up", summary: "Apply pending migrations", setup: (*runner).upCommand},
		{name: "down", summary: "Roll back the last applied migration, or more with -n, -to or -all", setup: (*runner).downCommand},
		{name: "redo", summary: "Roll back the last applied migration and apply it again", setup: (*runner).redoCommand},
		{name: "reset", summary: "Roll back every applied migration, then apply every migration", setup: (*runner).resetCommand},
		{name: "status", summary: "Show applied, pending and missing migrations", setup: (*runner).statusCommand},
		{name: "mark", summary: "Record pending migrations as applied without running them", setup: (*runner).markCommand},
		{name: "unmark", summary: "Record the last applied migration as not applied without rolling it back", setup: (*runner).unmarkCommand},
		{name: "new", args: "<name>", summary: "Create a new migration file in -dir", setup: (*runner).newCommand},
		{name: "validate", summary: "Check that the migrations parse and follow the rules, without a database", setup: (*runner).validateCommand},
		{name: "version", summary: "Print the version", setup: (*runner).versionCommand},
	}
}

// Run runs the command line tool with args, which do not include the program
// name, and returns the exit status.
func Run(ctx context.Context, args []string, opts Options) int {
	r := newRunner(opts)
	inv, code := r.parse(args)
	if inv == nil {
		return code
	}

	if r.cfg.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.cfg.timeout)
		defer cancel()
	}
	if err := inv.run(ctx, inv.args); err != nil {
		if _, ok := errors.AsType[*usageError](err); ok {
			fmt.Fprintf(r.stderr, "%s %s: %v\n", r.name, inv.cmd.name, err)
			inv.fs.Usage()
			return ExitUsage
		}
		msg := errorMessage(err)
		if r.cfg.logFormat == "json" {
			r.jsonLogger(slog.LevelInfo).Error("command failed", "command", inv.cmd.name, "error", msg)
		} else {
			fmt.Fprintf(r.stderr, "%s %s: %s\n", r.name, inv.cmd.name, msg)
		}
		return ExitError
	}
	return ExitOK
}

// libraryPrefix starts the messages of the errors which package migrasql
// returns.
const libraryPrefix = "migrasql: "

// libraryHints pairs each hint in the library's errors, which names a Migrator
// setting or a Go API, with the flags or command which do the same. A hint
// tied to an error is replaced only in errors which wrap it.
var libraryHints = []struct {
	err        error
	hint, flag string
}{
	{migrasql.ErrChanged, "unset RejectChanged", "pass -reject-changed=false"},
	{migrasql.ErrMissing, "set AllowMissing", "pass -allow-missing"},
	{migrasql.ErrMissing, "remove its record with Mark", "remove its record with unmark -allow-missing"},
	{migrasql.ErrOutOfOrder, "set AllowOutOfOrder", "pass -allow-out-of-order"},
	{migrasql.ErrNoDown, "set AllowNoDown", "pass -allow-no-down"},
	{nil, "use PostgresLock or MySQLLock, or no lock and one migrator at a time", "pass -lock postgres or -lock mysql, or -lock none and run one migrator at a time"},
	{nil, "use no lock and one migrator at a time, or a LockFunc of your own", "pass -lock none and run one migrator at a time"},
}

// errorMessage returns the message of err without libraryPrefix, which the
// program and command names replace, on each of its lines, as errors.Join
// puts each joined error on a line. Its hints name flags rather than Migrator
// settings.
func errorMessage(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, libraryPrefix)
	}
	msg := strings.Join(lines, "\n")
	for _, h := range libraryHints {
		if h.err == nil || errors.Is(err, h.err) {
			msg = strings.ReplaceAll(msg, h.hint, h.flag)
		}
	}
	return msg
}

func newRunner(opts Options) *runner {
	r := &runner{
		opts:   opts,
		cfg:    config{urlEnv: defaultURLEnv, dir: cmp.Or(opts.Dir, "migrations"), lock: "auto", logFormat: "text"},
		set:    make(map[string]bool),
		name:   cmp.Or(opts.Name, "migrasql"),
		stdout: opts.Stdout,
		stderr: opts.Stderr,
		now:    opts.now,
	}
	if m := opts.Migrator; m != nil {
		r.cfg.table, r.cfg.schema = m.Table, m.Schema
		r.cfg.allowOutOfOrder, r.cfg.allowMissing, r.cfg.allowNoDown = m.AllowOutOfOrder, m.AllowMissing, m.AllowNoDown
		r.cfg.rejectChanged = m.RejectChanged
	}
	if r.stdout == nil {
		r.stdout = os.Stdout
	}
	if r.stderr == nil {
		r.stderr = os.Stderr
	}
	if r.now == nil {
		r.now = time.Now
	}
	r.program = flag.NewFlagSet(r.name, flag.ContinueOnError)
	if opts.Flags != nil {
		opts.Flags(r.program)
	}
	return r
}

// invocation is a command line which parsed, ready to run with its
// positional arguments.
type invocation struct {
	cmd  *command
	fs   *flag.FlagSet
	args []string
	run  func(ctx context.Context, args []string) error
}

// parse parses the command line and records which flags it gives. It returns
// nil if there is nothing to run, for help or an invalid command line, with
// the exit status.
func (r *runner) parse(args []string) (*invocation, int) {
	global := flag.NewFlagSet(r.name, flag.ContinueOnError)
	global.SetOutput(r.stderr)
	r.globalFlags(global)
	global.Usage = func() { r.usage(global) }
	if err := r.parseFlags(global, args, func() error { return global.Parse(args) }); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, ExitOK
		}
		return nil, ExitUsage
	}
	global.Visit(func(f *flag.Flag) { r.set[f.Name] = true })
	if global.NArg() == 0 {
		r.usage(global)
		return nil, ExitUsage
	}

	name, rest := global.Arg(0), global.Args()[1:]
	if name == "help" {
		return nil, r.help(global, rest)
	}
	var cmd *command
	for _, c := range commands() {
		if c.name == name {
			cmd = &c
			break
		}
	}
	if cmd == nil {
		fmt.Fprintf(r.stderr, "%s: unknown command %s, run \"%s help\" for a list\n", r.name, quoteArg(name), r.name)
		return nil, ExitUsage
	}

	fs := r.commandFlags(*cmd)
	run := cmd.setup(r, fs)
	var positional []string
	err := r.parseFlags(fs, rest, func() (err error) {
		positional, err = parseInterspersed(fs, rest)
		return err
	})
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, ExitOK
		}
		return nil, ExitUsage
	}
	fs.Visit(func(f *flag.Flag) { r.set[f.Name] = true })
	return &invocation{cmd: cmd, fs: fs, args: positional, run: run}, ExitOK
}

// parseFlags calls parse, which parses args with fs. It reports a mistake
// like the other usage errors, after the program and command names, followed
// by the usage, which is all that -h prints.
func (r *runner) parseFlags(fs *flag.FlagSet, args []string, parse func() error) error {
	usage := fs.Usage
	fs.Usage = func() {}
	fs.SetOutput(io.Discard)
	err := parse()
	fs.SetOutput(r.stderr)
	fs.Usage = usage
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(r.stderr, "%s: %s\n", fs.Name(), hideArgs(err.Error(), args))
		}
		usage()
	}
	return err
}

// hideArgs hides the quoted arguments in a flag package error which quoteArg
// does not show, such as a database URL given as the value of the wrong flag,
// alone or after "-flag=".
func hideArgs(msg string, args []string) string {
	for _, arg := range args {
		values := []string{arg}
		if _, value, ok := strings.Cut(arg, "="); ok {
			values = append(values, value)
		}
		for _, value := range values {
			if quoted, hidden := strconv.Quote(value), quoteArg(value); hidden != quoted {
				msg = strings.ReplaceAll(msg, quoted, hidden)
			}
		}
	}
	return msg
}

// parseInterspersed parses args with fs like fs.Parse, except that flags may
// also follow positional arguments, as in "new add_users -dir db". An argument
// "--" ends the flags. It returns the positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case len(arg) < 2 || arg[0] != '-':
			positional = append(positional, arg)
		default:
			flags = append(flags, arg)
			// Like the flag package, a flag which is not a boolean and has
			// no "=value" takes the next argument as its value, even if
			// that starts with a dash.
			name := strings.TrimPrefix(arg[1:], "-")
			if f := fs.Lookup(name); f != nil && !isBoolFlag(f) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return positional, nil
}

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// globalFlags registers the flags every command accepts. The defaults are the
// current configuration, so the flags can be given before or after the command
// name. Flags for settings the program provides are left out, and the
// program's own flags are added.
func (r *runner) globalFlags(fs *flag.FlagSet) {
	c := &r.cfg
	m := r.opts.Migrator
	// The flag package shows no default for an empty value, so the
	// defaults which are not the flag's value are written out.
	urlDefault := "$" + defaultURLEnv
	dirUsage := "`directory` of migration files"
	if r.embedded() {
		dirUsage = "`directory` which new writes migration files to, which must exist"
	}
	if !r.programDB() {
		fs.StringVar(&c.url, "url", c.url, "database `URL`, such as postgres://user:pass@host/db, mysql://user:pass@host/db or sqlite:path.db (default "+urlDefault+")")
		// Help would show a -url given before the command as the default,
		// secrets included.
		fs.Lookup("url").DefValue = ""
		fs.StringVar(&c.urlEnv, "url-env", c.urlEnv, "`name` of the environment variable which holds the database URL, read when -url is not given")
		fs.StringVar(&c.driver, "driver", c.driver, "database/sql `driver` name (default chosen by the URL scheme); a URL which is not postgres, mysql or sqlite is passed to it unchanged")
	}
	fs.StringVar(&c.dir, "dir", c.dir, dirUsage)
	if m == nil || m.Table == "" {
		fs.StringVar(&c.table, "table", c.table, "history table `name` (default "+strconv.Quote(migrasql.DefaultTable)+")")
	}
	if m == nil || m.Schema == "" {
		fs.StringVar(&c.schema, "schema", c.schema, "`schema` which holds the history table")
	}
	if !r.programLock() {
		fs.StringVar(&c.lock, "lock", c.lock, "migration lock `mode`: auto, postgres, mysql or none; auto locks PostgreSQL and MySQL only")
	}
	fs.DurationVar(&c.timeout, "timeout", c.timeout, "time limit for the command, including the wait for the lock, such as 30s or 5m (default no limit)")
	fs.BoolVar(&c.allowOutOfOrder, "allow-out-of-order", c.allowOutOfOrder, "apply pending migrations which sort before applied ones")
	fs.BoolVar(&c.allowMissing, "allow-missing", c.allowMissing, "ignore applied migrations which are not in the source")
	fs.BoolVar(&c.allowNoDown, "allow-no-down", c.allowNoDown, "roll back migrations without Down statements by only removing them from the history table")
	fs.BoolVar(&c.rejectChanged, "reject-changed", c.rejectChanged, "fail instead of warning when an applied migration was changed, and make status exit 1")
	fs.BoolVar(&c.verbose, "v", c.verbose, "also show each statement and each wait for the lock")
	fs.StringVar(&c.logFormat, "log-format", c.logFormat, "progress `format`: text, or json for JSON lines on stderr, errors included")
	// Sharing each Value keeps a value given before the command, and the
	// default from before any was given keeps it out of help.
	r.program.VisitAll(func(f *flag.Flag) {
		fs.Var(f.Value, f.Name, f.Usage)
		fs.Lookup(f.Name).DefValue = f.DefValue
	})
}

func (r *runner) commandFlags(cmd command) *flag.FlagSet {
	fs := flag.NewFlagSet(r.name+" "+cmd.name, flag.ContinueOnError)
	fs.SetOutput(r.stderr)
	r.globalFlags(fs)
	global := make(map[string]bool)
	fs.VisitAll(func(f *flag.Flag) { global[f.Name] = true })
	fs.Usage = func() {
		usage := r.name + " " + cmd.name + " [flags]"
		if cmd.args != "" {
			usage += " " + cmd.args
		}
		w := fs.Output()
		fmt.Fprintf(w, "Usage: %s\n\n%s.\n", usage, cmd.summary)
		// The command's own flags come first, so they don't get lost among
		// the global ones.
		own, rest := flag.NewFlagSet("", flag.ContinueOnError), flag.NewFlagSet("", flag.ContinueOnError)
		own.SetOutput(w)
		rest.SetOutput(w)
		fs.VisitAll(func(f *flag.Flag) {
			to := own
			if global[f.Name] {
				to = rest
			}
			to.Var(f.Value, f.Name, f.Usage)
			to.Lookup(f.Name).DefValue = f.DefValue
		})
		if len(global) < countFlags(fs) {
			fmt.Fprintf(w, "\nFlags:\n")
			own.PrintDefaults()
		}
		fmt.Fprintf(w, "\nGlobal flags, which may also come before the command:\n")
		rest.PrintDefaults()
	}
	return fs
}

func countFlags(fs *flag.FlagSet) int {
	n := 0
	fs.VisitAll(func(*flag.Flag) { n++ })
	return n
}

func (r *runner) usage(fs *flag.FlagSet) {
	w := fs.Output()
	fmt.Fprintf(w, "Usage: %s [flags] <command> [command flags]\n\nCommands:\n", r.name)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range commands() {
		fmt.Fprintf(tw, "  %s\t%s\n", c.name, c.summary)
	}
	fmt.Fprintf(tw, "  help\tShow help for a command\n")
	tw.Flush()
	fmt.Fprintf(w, "\nFlags, which may also follow the command:\n")
	fs.PrintDefaults()
	fmt.Fprintf(w, "\nRun \"%s help <command>\" for the flags of a command.\n", r.name)
}

// programDB reports whether the program provides the database, which the
// command line then can't replace.
func (r *runner) programDB() bool {
	return r.opts.OpenDB != nil || (r.opts.Migrator != nil && r.opts.Migrator.DB != nil)
}

// programLock reports whether the program provides the lock.
func (r *runner) programLock() bool {
	return r.opts.Migrator != nil && r.opts.Migrator.Lock != nil
}

// embedded reports whether the program provides the migrations.
func (r *runner) embedded() bool {
	return r.opts.Migrator != nil && r.opts.Migrator.Source != nil
}

func (r *runner) help(global *flag.FlagSet, args []string) int {
	if len(args) == 0 || args[0] == "help" {
		global.SetOutput(r.stdout)
		r.usage(global)
		return ExitOK
	}
	for _, c := range commands() {
		if c.name == args[0] {
			fs := r.commandFlags(c)
			c.setup(r, fs)
			fs.SetOutput(r.stdout)
			fs.Usage()
			return ExitOK
		}
	}
	fmt.Fprintf(r.stderr, "%s help: unknown command %s, run \"%s help\" for a list\n", r.name, quoteArg(args[0]), r.name)
	return ExitUsage
}

func noArgs(args []string) error {
	if len(args) > 0 {
		return usagef("unexpected argument %s", quoteArg(args[0]))
	}
	return nil
}

// quoteArg quotes a command line argument for an error message if it is a
// plain word or path, such as a mistyped command. Any other argument, such as
// a database URL given without -url, can hold secrets, so it is not shown.
func quoteArg(arg string) string {
	for _, c := range arg {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == '-', c == '_', c == '.', c == '/':
		default:
			return "(not shown, as it may hold secrets)"
		}
	}
	return fmt.Sprintf("%q", arg)
}

// source returns where the migrations come from: the program, or -dir. -dir
// is a usage error when the program provides them, because only new uses it
// then.
func (r *runner) source() (migrasql.MigrationSource, error) {
	switch {
	case !r.embedded():
		return &migrasql.DirMigrationSource{Dir: r.cfg.dir}, nil
	case r.set["dir"]:
		return nil, usagef("-dir is only used by new, the migrations are built into the program")
	default:
		return r.opts.Migrator.Source, nil
	}
}

// databaseURL returns the database URL from the command line or the
// environment, or "" when the program provides the database.
func (r *runner) databaseURL() string {
	if r.programDB() {
		return ""
	}
	if r.cfg.url != "" {
		return r.cfg.url
	}
	return os.Getenv(r.cfg.urlEnv)
}

// migrator returns the Migrator for a command, which prints progress, and a
// function which closes its database if the command opened it. It starts from
// Options.Migrator, uses the program's database if there is one, and applies
// the flags.
func (r *runner) migrator(ctx context.Context) (*migrasql.Migrator, func(), error) {
	// -lock is left out when the program has a lock.
	keepLock := r.programLock()
	if !keepLock {
		if _, err := lockFor(r.cfg.lock, engineUnknown); err != nil {
			return nil, nil, &usageError{msg: err.Error()}
		}
	}
	onEvent, err := r.eventHandler()
	if err != nil {
		return nil, nil, err
	}
	source, err := r.source()
	if err != nil {
		return nil, nil, err
	}

	var m migrasql.Migrator
	if r.opts.Migrator != nil {
		m = *r.opts.Migrator
	}
	m.Source = source
	m.Table, m.Schema = r.cfg.table, r.cfg.schema
	m.AllowOutOfOrder, m.AllowMissing, m.AllowNoDown = r.cfg.allowOutOfOrder, r.cfg.allowMissing, r.cfg.allowNoDown
	m.RejectChanged = r.cfg.rejectChanged
	if appEvent := m.OnEvent; appEvent != nil {
		m.OnEvent = func(event migrasql.Event) {
			onEvent(event)
			appEvent(event)
		}
	} else {
		m.OnEvent = onEvent
	}

	if r.programDB() {
		if !keepLock {
			if r.cfg.lock == "auto" {
				m.Lock = migrasql.AutoLock
			} else if m.Lock, err = lockFor(r.cfg.lock, engineUnknown); err != nil {
				return nil, nil, err
			}
		}
		if m.DB != nil {
			return &m, func() {}, nil
		}
		if m.DB, err = r.opts.OpenDB(ctx); err != nil {
			return nil, nil, fmt.Errorf("open the database: %w", err)
		}
		if m.DB == nil {
			return nil, nil, errors.New("open the database: OpenDB returned no database")
		}
		db := m.DB
		return &m, func() { db.Close() }, nil
	}

	rawURL := r.databaseURL()
	if rawURL == "" {
		return nil, nil, fmt.Errorf("no database URL, set %s or pass -url", r.cfg.urlEnv)
	}
	db, err := resolveDatabase(rawURL, r.cfg.driver, sql.Drivers(), r.opts.Open == nil)
	if err != nil {
		return nil, nil, err
	}
	if !keepLock {
		if m.Lock, err = lockFor(r.cfg.lock, db.engine); err != nil {
			return nil, nil, err
		}
	}

	var handle *sql.DB
	if r.opts.Open != nil {
		handle, err = r.opts.Open(ctx, db.driver, db.dsn)
	} else {
		handle, err = sql.Open(db.driver, db.dsn)
	}
	if err != nil {
		// Neither the URL nor the data source name is shown, since either
		// can hold secrets, even when it cannot be parsed.
		return nil, nil, fmt.Errorf("open the database: %w", err)
	}
	m.DB = handle
	return &m, func() { handle.Close() }, nil
}

// eventHandler returns how progress is reported: readable lines from
// printEvent, or JSON records on stderr from migrasql.LogEvents, which -v
// lowers to the debug level so statements and lock waits are included.
func (r *runner) eventHandler() (func(migrasql.Event), error) {
	switch r.cfg.logFormat {
	case "text":
		return r.printEvent, nil
	case "json":
		level := slog.LevelInfo
		if r.cfg.verbose {
			level = slog.LevelDebug
		}
		return migrasql.LogEvents(r.jsonLogger(level)), nil
	default:
		return nil, usagef("-log-format is %q, want text or json", r.cfg.logFormat)
	}
}

// jsonLogger writes JSON records to stderr for -log-format json, so a failed
// command's error is a record like its progress.
func (r *runner) jsonLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(r.stderr, &slog.HandlerOptions{Level: level}))
}

func (r *runner) printEvent(event migrasql.Event) {
	var verb string
	switch {
	case event.Direction == migrasql.Down && event.Marked:
		verb = "marking not applied"
	case event.Direction == migrasql.Down:
		verb = "rolling back"
	case event.Marked:
		verb = "marking applied"
	default:
		verb = "applying"
	}
	indent := ""
	if r.cfg.verbose {
		indent = "  "
	}
	switch event.Kind {
	case migrasql.EventChanged:
		fmt.Fprintf(r.stderr, "warning: %s was changed after being applied, its Up section no longer matches the recorded checksum\n", event.Migration.ID)
	case migrasql.EventMissing:
		fmt.Fprintf(r.stderr, "warning: applied migration %s is not in the source; a newer release may have applied it, or its file was deleted or renamed\n", event.Migration.ID)
	case migrasql.EventLockWaiting:
		if r.cfg.verbose {
			fmt.Fprintln(r.stderr, "waiting for the migration lock")
		}
	case migrasql.EventLocked:
		if r.cfg.verbose {
			fmt.Fprintf(r.stderr, "acquired the migration lock (%s)\n", event.Duration.Round(time.Millisecond))
		}
	case migrasql.EventStarted:
		if r.cfg.verbose {
			fmt.Fprintf(r.stdout, "%s %s\n", verb, event.Migration.ID)
		} else {
			fmt.Fprintf(r.stdout, "%s %s ... ", verb, event.Migration.ID)
		}
	case migrasql.EventStatement:
		if r.cfg.verbose {
			location := fmt.Sprintf("statement %d of %d", event.Statement, event.Statements)
			if event.Line > 0 {
				location += fmt.Sprintf(" on line %d", event.Line)
			}
			fmt.Fprintf(r.stdout, "  %s (%s): %s\n", location, event.Duration.Round(time.Millisecond), abbreviate(event.SQL))
		}
	case migrasql.EventCompleted:
		fmt.Fprintf(r.stdout, "%sdone (%s)\n", indent, event.Duration.Round(time.Millisecond))
	case migrasql.EventFailed:
		fmt.Fprintf(r.stdout, "%sfailed (%s)\n", indent, event.Duration.Round(time.Millisecond))
	}
}

// selection holds the flags which choose migrations.
type selection struct {
	max    int
	target string
	all    bool
	dryRun bool
}

// register registers the flags of a command which runs migrations in
// direction or, if mark is true, only records them.
func (s *selection) register(fs *flag.FlagSet, direction migrasql.MigrationDirection, mark bool) {
	apply, rollBack := "apply", "roll back"
	if mark {
		apply, rollBack = "mark", "unmark"
	}
	if direction == migrasql.Up {
		fs.IntVar(&s.max, "n", 0, apply+" at most `N` migrations (default all pending)")
		fs.StringVar(&s.target, "to", "", apply+" pending migrations up to and including this migration `ID`")
	} else {
		fs.IntVar(&s.max, "n", 1, rollBack+" at most `N` migrations")
		fs.StringVar(&s.target, "to", "", rollBack+" the migrations applied after this migration `ID`, which stays applied")
		fs.BoolVar(&s.all, "all", false, rollBack+" every applied migration")
	}
	if !mark {
		fs.BoolVar(&s.dryRun, "dry-run", false, "print the SQL which would run instead of running it")
	}
}

// options returns the ExecOptions for the flags, given the names of the flags
// on the command line.
func (s *selection) options(direction migrasql.MigrationDirection, given map[string]bool) (migrasql.ExecOptions, error) {
	// The library takes a Max of zero to mean its default, every pending
	// migration for Up, rather than none, so an explicit -n 0 is refused.
	if given["n"] && s.max < 1 {
		return migrasql.ExecOptions{}, usagef("-n is %d, want 1 or more", s.max)
	}
	opts := migrasql.ExecOptions{Max: s.max, Target: s.target}
	if direction == migrasql.Down {
		switch {
		case s.all && (given["n"] || s.target != ""):
			return opts, usagef("-all cannot be combined with -n or -to")
		case s.all:
			opts.Max, opts.All = 0, true
		case s.target != "" && !given["n"]:
			opts.Max = 0
		}
	}
	return opts, nil
}

func (r *runner) execCommand(fs *flag.FlagSet, direction migrasql.MigrationDirection, mark bool) func(context.Context, []string) error {
	var sel selection
	sel.register(fs, direction, mark)
	return func(ctx context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		opts, err := sel.options(direction, r.set)
		if err != nil {
			return err
		}
		m, closeDB, err := r.migrator(ctx)
		if err != nil {
			return err
		}
		defer closeDB()

		var done []*migrasql.Migration
		switch {
		case sel.dryRun:
			m.OnEvent = nil
			if done, err = m.Plan(ctx, direction, opts); err != nil {
				return err
			}
			r.printPlan(done, direction)
			return nil
		case mark:
			done, err = m.Mark(ctx, direction, opts)
		default:
			done, err = m.Exec(ctx, direction, opts)
		}
		if err != nil {
			return err
		}
		if len(done) == 0 {
			switch {
			case direction == migrasql.Up:
				fmt.Fprintln(r.stdout, "no pending migrations")
			case mark:
				fmt.Fprintln(r.stdout, "no applied migrations to unmark")
			default:
				fmt.Fprintln(r.stdout, "no applied migrations to roll back")
			}
		}
		return nil
	}
}

func (r *runner) printPlan(planned []*migrasql.Migration, direction migrasql.MigrationDirection) {
	if len(planned) == 0 {
		fmt.Fprintf(r.stdout, "-- no migrations to run %s\n", direction)
		return
	}
	for i, migration := range planned {
		statements, noTransaction := migration.UpStatements, migration.NoTransactionUp
		if direction == migrasql.Down {
			statements, noTransaction = migration.DownStatements, migration.NoTransactionDown
		}
		if i > 0 {
			fmt.Fprintln(r.stdout)
		}
		note := ""
		if noTransaction {
			note = " notransaction"
		}
		fmt.Fprintf(r.stdout, "-- %s %s%s\n", direction, migration.ID, note)
		for _, statement := range statements {
			fmt.Fprintf(r.stdout, "%s;\n", statement)
		}
	}
}

func (r *runner) upCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	return r.execCommand(fs, migrasql.Up, false)
}

func (r *runner) downCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	return r.execCommand(fs, migrasql.Down, false)
}

func (r *runner) markCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	return r.execCommand(fs, migrasql.Up, true)
}

func (r *runner) unmarkCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	return r.execCommand(fs, migrasql.Down, true)
}

func (r *runner) redoCommand(*flag.FlagSet) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		m, closeDB, err := r.migrator(ctx)
		if err != nil {
			return err
		}
		defer closeDB()
		// Applying a migration again is not out of order, even if a later
		// one was applied before it, and the checks below make sure that
		// only that migration is applied. Down ignores AllowOutOfOrder.
		m.AllowOutOfOrder = true

		down, err := m.Plan(ctx, migrasql.Down, migrasql.ExecOptions{Max: 1})
		if err != nil {
			return err
		}
		if len(down) == 0 {
			fmt.Fprintln(r.stdout, "no applied migrations to redo")
			return nil
		}
		id := down[0].ID
		// While id is applied, planning up to it finds the pending
		// migrations which applying it again would apply first. Refusing
		// before the rollback leaves the database as it was.
		before, err := m.Plan(ctx, migrasql.Up, migrasql.ExecOptions{Target: id})
		if err != nil {
			return err
		}
		if len(before) > 0 {
			return fmt.Errorf("applying %q again would first apply %s; run up to apply pending migrations", id, quoteIDs(before))
		}

		up := migrasql.ExecOptions{Target: id, Max: 1}
		done, err := m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{Max: 1})
		if err != nil {
			return err
		}
		if len(done) != 1 || done[0].ID != id {
			return fmt.Errorf("rolled back %s instead of %q, another migrator may be running", quoteIDs(done), id)
		}
		planned, err := m.Plan(ctx, migrasql.Up, up)
		if err != nil {
			return err
		}
		if len(planned) != 1 || planned[0].ID != id {
			return fmt.Errorf("rolled back %q but did not apply it again, another migrator may be running; run up to apply pending migrations", id)
		}
		_, err = m.Exec(ctx, migrasql.Up, up)
		return err
	}
}

func (r *runner) resetCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	confirmed := fs.Bool("yes", false, "confirm rolling back every applied migration")
	return func(ctx context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		if !*confirmed {
			return usagef("-yes is required to confirm rolling back every applied migration, which can delete data")
		}
		m, closeDB, err := r.migrator(ctx)
		if err != nil {
			return err
		}
		defer closeDB()

		down, err := m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{All: true})
		if err != nil {
			return err
		}
		up, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
		if err != nil {
			return err
		}
		if len(down) == 0 && len(up) == 0 {
			fmt.Fprintln(r.stdout, "no migrations to reset")
		}
		return nil
	}
}

// quoteIDs returns the quoted IDs of migrations, separated by commas, or
// "nothing" if there are none.
func quoteIDs(migrations []*migrasql.Migration) string {
	if len(migrations) == 0 {
		return "nothing"
	}
	quoted := make([]string, 0, len(migrations))
	for _, migration := range migrations {
		quoted = append(quoted, strconv.Quote(migration.ID))
	}
	return strings.Join(quoted, ", ")
}

type statusJSON struct {
	ID         string    `json:"id"`
	State      string    `json:"state"`
	AppliedAt  time.Time `json:"applied_at,omitzero"`
	Checksum   string    `json:"checksum,omitempty"`
	Changed    bool      `json:"changed"`
	DurationMS int64     `json:"duration_ms,omitempty"`
}

func (r *runner) statusCommand(fs *flag.FlagSet) func(context.Context, []string) error {
	asJSON := fs.Bool("json", false, "print the status as JSON")
	return func(ctx context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		m, closeDB, err := r.migrator(ctx)
		if err != nil {
			return err
		}
		defer closeDB()

		statuses, err := m.Status(ctx)
		if err != nil {
			return err
		}
		if err := r.printStatus(statuses, *asJSON); err != nil {
			return err
		}
		if r.cfg.rejectChanged {
			var changed []string
			for _, s := range statuses {
				if s.Changed {
					changed = append(changed, strconv.Quote(s.ID))
				}
			}
			switch {
			case len(changed) == 1:
				return fmt.Errorf("applied migration %s was changed after being applied; restore it", changed[0])
			case len(changed) > 1:
				return fmt.Errorf("applied migrations %s were changed after being applied; restore them", strings.Join(changed, ", "))
			}
		}
		return nil
	}
}

func (r *runner) printStatus(statuses []migrasql.MigrationStatus, asJSON bool) error {
	if asJSON {
		out := make([]statusJSON, 0, len(statuses))
		for _, s := range statuses {
			out = append(out, statusJSON{ID: s.ID, State: s.State.String(), AppliedAt: s.AppliedAt.UTC(), Checksum: s.Checksum, Changed: s.Changed, DurationMS: s.Duration.Milliseconds()})
		}
		enc := json.NewEncoder(r.stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	if len(statuses) == 0 {
		fmt.Fprintln(r.stdout, "no migrations")
		return nil
	}
	tw := tabwriter.NewWriter(r.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATE\tAPPLIED AT\tDURATION")
	counts := map[migrasql.MigrationState]int{}
	for _, s := range statuses {
		counts[s.State]++
		state := s.State.String()
		if s.Changed {
			state += " (changed)"
		}
		applied := "-"
		if !s.AppliedAt.IsZero() {
			applied = s.AppliedAt.UTC().Format("2006-01-02 15:04:05 MST")
		}
		duration := "-"
		if s.Duration > 0 {
			duration = s.Duration.String()
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.ID, state, applied, duration)
	}
	tw.Flush()
	fmt.Fprintf(r.stdout, "\n%d applied, %d pending, %d missing\n", counts[migrasql.Applied], counts[migrasql.Pending], counts[migrasql.Missing])
	return nil
}

// migrationTemplate is the content of a file made by the new command.
const migrationTemplate = `-- +migrate Up


-- +migrate Down

`

var nameSeparators = regexp.MustCompile(`[^a-z0-9]+`)

func (r *runner) newCommand(*flag.FlagSet) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error {
		if len(args) != 1 {
			return usagef("want one migration name, such as add_users")
		}
		name := strings.Trim(nameSeparators.ReplaceAllString(strings.ToLower(args[0]), "_"), "_")
		if name == "" {
			return usagef("migration name %q has no letters or digits", args[0])
		}
		file := r.now().UTC().Format("20060102150405") + "_" + name + ".sql"
		// Check the ID by the library's rules, so that a name which is too
		// long fails here rather than in every later command.
		check := &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{{ID: file}}}
		if _, err := check.Load(ctx); err != nil {
			return usagef("%s", errorMessage(err))
		}
		// The program embeds the migrations in the directory, so it exists
		// in the program's source. Anywhere else, such as where the
		// program is deployed, a new file would never be embedded.
		if r.embedded() {
			if _, err := os.Stat(r.cfg.dir); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("directory %q does not exist; run new from the program's module root, where it embeds the migrations from", r.cfg.dir)
			}
		}
		if err := os.MkdirAll(r.cfg.dir, 0o755); err != nil {
			return err
		}
		path := filepath.Join(r.cfg.dir, file)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.WriteString(migrationTemplate); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Fprintf(r.stdout, "created %s\n", path)
		return nil
	}
}

func (r *runner) validateCommand(*flag.FlagSet) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		source, err := r.source()
		if err != nil {
			return err
		}
		migrations, err := source.Load(ctx)
		if err != nil {
			return err
		}
		scheme, _, _ := strings.Cut(r.databaseURL(), ":")
		e := engineOfScheme(scheme)
		if e == engineUnknown {
			e = engineOfDriver(r.cfg.driver)
		}
		var warnings []pgcheck.Warning
		if e == engineUnknown || e == enginePostgres {
			warnings = pgcheck.Check(migrations)
		}
		for _, warning := range warnings {
			fmt.Fprintf(r.stderr, "warning: %s: %s\n", warning, abbreviate(warning.SQL))
		}
		fmt.Fprint(r.stdout, countOf(len(migrations), "migration is valid", "migrations are valid"))
		if len(warnings) > 0 {
			fmt.Fprint(r.stdout, ", with "+countOf(len(warnings), "warning", "warnings"))
		}
		fmt.Fprintln(r.stdout)
		return nil
	}
}

// countOf returns n followed by the singular or the plural text.
func countOf(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return strconv.Itoa(n) + " " + plural
}

// abbreviate shortens a statement for one line of output, cutting it at the
// start of a character so that a multi-byte one is not split.
func abbreviate(statement string) string {
	const limit = 60
	if len(statement) <= limit {
		return statement
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(statement[cut]) {
		cut--
	}
	return statement[:cut] + "..."
}

func (r *runner) versionCommand(*flag.FlagSet) func(context.Context, []string) error {
	return func(_ context.Context, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		fmt.Fprintf(r.stdout, "%s %s\n", r.name, r.version())
		return nil
	}
}

func (r *runner) version() string {
	if r.opts.Version != "" {
		return r.opts.Version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "(unknown)"
	}
	if info.Main.Path == libraryPath {
		return info.Main.Version
	}
	for _, dep := range info.Deps {
		if dep.Path == libraryPath {
			if dep.Replace != nil {
				if dep.Replace.Version == "" {
					return "(devel)"
				}
				return dep.Replace.Version
			}
			return dep.Version
		}
	}
	return info.Main.Version
}
