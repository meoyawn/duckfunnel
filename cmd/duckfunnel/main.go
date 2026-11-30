// Command duckfunnel is product analytics in one binary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/server"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
	"github.com/meoyawn/duckfunnel/web"
	"golang.org/x/sync/errgroup"
)

const usage = `duckfunnel is product analytics in one binary.

  duckfunnel serve    --data DIR --base URL [--listen ADDR] [--trust-proxy]
  duckfunnel project  --data DIR --slug SLUG --name NAME
  duckfunnel owner    --data DIR --project SLUG [--name owner]
  duckfunnel invite   --data DIR --base URL --project SLUG [--role owner] [--label TEXT]
  duckfunnel sign-in  --data DIR --base URL --project SLUG
  duckfunnel client   --data DIR --project SLUG --name NAME --kind server|public [--events a,b]
  duckfunnel token    --data DIR --project SLUG --name NAME
  duckfunnel config   --data DIR --project SLUG < config.json
  duckfunnel version

"owner" makes an owner who signs in with a name and a key; run again, it replaces the key.
"project", "owner", "invite", "sign-in", "client", "token" and "config" work while the server runs.
SIGUSR1 makes the running server write backups.
`

const (
	shutdownTimeout = 20 * time.Second
	stdinLimit      = 64 << 10
	exitUsage       = 2
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout)
	stop()
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(exitUsage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "duckfunnel:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

// flags are every command's, each of which reads its own few.
type flags struct {
	data, base, listen, project, slug, name, role, label, kind, events string
	trustProxy                                                         bool
}

func run(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	command, rest := args[0], args[1:]
	switch command {
	case "version":
		_, err := fmt.Fprintln(output, version)
		return err
	case "query":
		return query(ctx, rest, input, output)
	}
	var given flags
	set := flag.NewFlagSet(command, flag.ContinueOnError)
	set.StringVar(&given.data, "data", "", "directory everything is kept in")
	set.StringVar(&given.base, "base", "", "public origin, such as https://analytics.example.com")
	set.StringVar(&given.listen, "listen", "127.0.0.1:8790", "address to listen on")
	set.BoolVar(&given.trustProxy, "trust-proxy", false, "take callers' addresses from X-Forwarded-For")
	set.StringVar(&given.project, "project", "", "project slug")
	set.StringVar(&given.slug, "slug", "", "new project's slug")
	set.StringVar(&given.name, "name", "", "name")
	set.StringVar(&given.role, "role", domain.RoleOwner().String(), "owner, admin or viewer")
	set.StringVar(&given.label, "label", "", "whom the link is for")
	set.StringVar(&given.kind, "kind", "", "server or public")
	set.StringVar(&given.events, "events", "", "events a public client may send, separated by commas")
	if err := set.Parse(rest); err != nil {
		return errUsage
	}
	if given.data == "" || set.NArg() > 0 {
		return errUsage
	}
	if command == "serve" {
		return serve(ctx, given)
	}
	return administer(ctx, command, given, input, output)
}

// query is the process an agent's SQL runs in.
func query(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) != 1 {
		return errUsage
	}
	text, err := io.ReadAll(io.LimitReader(input, stdinLimit))
	if err != nil {
		return fmt.Errorf("read SQL: %w", err)
	}
	return warehouse.RunQuery(ctx, args[0], string(text), output)
}

func parseBase(text string) (*url.URL, error) {
	base, err := url.Parse(text)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("base %q must be an origin, such as https://analytics.example.com", text)
	}
	return base, nil
}

func serve(ctx context.Context, given flags) error {
	base, err := parseBase(given.base)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find this program: %w", err)
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	running, err := server.New(ctx, server.Options{
		Data: given.data, Base: base, TrustProxy: given.trustProxy, Assets: web.Dashboard(),
		Outbound: server.NewOutbound(), Log: log, Executable: executable,
	})
	if err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", given.listen)
	if err != nil {
		return errors.Join(fmt.Errorf("listen on %q: %w", given.listen, err), running.Close())
	}
	log.InfoContext(ctx, "listening", "address", listener.Addr().String(), "version", version)
	return errors.Join(attend(ctx, running, listener, log), running.Close())
}

// attend serves until the context ends, then lets the requests in flight finish.
func attend(ctx context.Context, running *server.Server, listener net.Listener, log *slog.Logger) error {
	web := running.HTTP()
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		if err := web.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	})
	group.Go(func() error {
		<-ctx.Done()
		stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		return web.Shutdown(stopping)
	})
	group.Go(func() error {
		running.Maintain(ctx)
		return nil
	})
	group.Go(func() error {
		backUpWhenAsked(ctx, running, log)
		return nil
	})
	return group.Wait()
}

func backUpWhenAsked(ctx context.Context, running *server.Server, log *slog.Logger) {
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGUSR1)
	defer signal.Stop(asked)
	for {
		select {
		case <-ctx.Done():
			return
		case <-asked:
			paths, err := running.Backup(ctx)
			if err != nil {
				log.ErrorContext(ctx, "backup failed", "error", err)
				continue
			}
			log.InfoContext(ctx, "backed up", "paths", paths)
		}
	}
}

// administer changes the control database next to a running server.
func administer(ctx context.Context, command string, given flags, input io.Reader, output io.Writer) error {
	store, err := control.Open(ctx, given.data)
	if err != nil {
		return err
	}
	defer store.Close()
	if command == "project" {
		project, err := store.NewProject(ctx, given.slug, given.name, "")
		if err != nil {
			return err
		}
		return show(output, map[string]string{"id": project.ID, "slug": project.Slug})
	}
	project, err := store.Project(ctx, given.project)
	if err != nil {
		return fmt.Errorf("project %q: %w", given.project, err)
	}
	if known, ok := map[string]func(
		context.Context, *control.Store, *control.Project, flags, io.Writer,
	) error{"owner": owner, "invite": invite, "sign-in": signIn, "client": client, "token": token}[command]; ok {
		return known(ctx, store, project, given, output)
	}
	if command != "config" {
		return errUsage
	}
	var config domain.Config
	if err := json.NewDecoder(io.LimitReader(input, stdinLimit)).Decode(&config); err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	return store.SaveConfig(ctx, project.ID, config)
}

func owner(ctx context.Context, store *control.Store, project *control.Project, given flags, output io.Writer) error {
	name := strings.TrimSpace(given.name)
	if name == "" {
		name = domain.RoleOwner().String()
	}
	key, err := store.NewOwnerKey(ctx, project.ID, name)
	if err != nil {
		return err
	}
	return show(output, map[string]string{"name": name, "key": key})
}

func invite(ctx context.Context, store *control.Store, project *control.Project, given flags, output io.Writer) error {
	base, err := parseBase(given.base)
	if err != nil {
		return err
	}
	role, err := domain.NewRoleFromValue(given.role)
	if err != nil {
		return err
	}
	link, err := store.NewInvite(ctx, project.ID, role, given.label)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, base.JoinPath("join", link))
	return err
}

func signIn(ctx context.Context, store *control.Store, project *control.Project, given flags, output io.Writer) error {
	base, err := parseBase(given.base)
	if err != nil {
		return err
	}
	owner, err := store.AnyOwner(ctx, project.ID)
	if err != nil {
		return fmt.Errorf("owner of project %q: %w", project.Slug, err)
	}
	link, err := store.NewSignInLink(ctx, owner.ID, "made on the server")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, base.JoinPath("join", link))
	return err
}

func client(ctx context.Context, store *control.Store, project *control.Project, given flags, output io.Writer) error {
	kind, err := domain.NewClientKindFromValue(given.kind)
	if err != nil {
		return err
	}
	events := []string{}
	if given.events != "" {
		events = strings.Split(given.events, ",")
	}
	made, secret, err := store.NewClient(ctx, project.ID, given.name, kind, events)
	if err != nil {
		return err
	}
	return show(output, map[string]string{"id": made.ID, "secret": secret})
}

// token makes a token of the project's first owner, for an agent on the operator's own machine.
func token(ctx context.Context, store *control.Store, project *control.Project, given flags, output io.Writer) error {
	owner, err := store.AnyOwner(ctx, project.ID)
	if err != nil {
		return fmt.Errorf("owner of project %q: %w", project.Slug, err)
	}
	made, err := store.NewAPIToken(ctx, owner.ID, given.name)
	if err != nil {
		return err
	}
	return show(output, map[string]string{"token": made})
}

func show(output io.Writer, value any) error {
	if err := json.NewEncoder(output).Encode(value); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}
