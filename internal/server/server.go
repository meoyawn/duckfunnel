// Package server is the HTTP side: ingest, the dashboard's API, passkeys, OAuth and MCP.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/meoyawn/duckfunnel/api"
	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/openapi"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

const (
	maxAPIBody    = 64 << 10
	projectsPath  = "projects"
	headerTimeout = 10 * time.Second
	readTimeout   = 30 * time.Second
	idleTimeout   = 2 * time.Minute
)

// Options configure a server.
type Options struct {
	// Data is the directory everything is kept in.
	Data string
	// Base is the public origin, such as https://analytics.example.com.
	Base *url.URL
	// MCPOrigins are more public origins that serve the MCP alone, such as https://agents.example.com: an agent
	// may name its connection after the host. Base stays their authorization server, so people sign in there.
	MCPOrigins []*url.URL
	// TrustProxy takes a caller's address from the last X-Forwarded-For entry.
	TrustProxy bool
	// Assets is the dashboard.
	Assets fs.FS
	// Outbound fetches OAuth client metadata documents.
	Outbound *http.Client
	Log      *slog.Logger
	// Executable runs agents' SQL in a process of its own.
	Executable string
}

// Server serves everything.
type Server struct {
	options   Options
	control   *control.Store
	project   *control.Project
	warehouse *warehouse.Warehouse
	presence  *presence
	passkeys  *webauthn.WebAuthn
	log       *slog.Logger
	limits    *limits
	programs  *programs
	// queries lets a few agents' queries run at once.
	queries chan struct{}

	mu      sync.Mutex
	clients map[string]*heldClient
}

// New opens the data and prepares the server.
func New(ctx context.Context, options Options) (*Server, error) {
	passkeys, err := webauthn.New(&webauthn.Config{
		RPID:          options.Base.Hostname(),
		RPDisplayName: "duckfunnel",
		RPOrigins:     []string{options.Base.Scheme + "://" + options.Base.Host},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("configure passkeys for %q: %w", options.Base, err)
	}
	store, err := control.Open(ctx, options.Data)
	if err != nil {
		return nil, err
	}
	project, err := store.Project(ctx)
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	open, err := warehouse.Open(warehouseDir(options.Data, project.ID))
	if err != nil {
		return nil, errors.Join(err, store.Close())
	}
	s := &Server{
		options: options, control: store, project: project, warehouse: open, presence: newPresence(),
		passkeys: passkeys, log: options.Log, limits: newLimits(),
		programs: newPrograms(options.Outbound), queries: make(chan struct{}, maxQueries),
		clients: map[string]*heldClient{},
	}
	if err := s.loadClients(ctx); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// warehouseDir keeps an existing projects/<id> layout working, while new installs store DuckDB right in data.
func warehouseDir(data, projectID string) string {
	legacy := filepath.Join(data, projectsPath, projectID)
	if _, err := os.Stat(filepath.Join(legacy, "events.duckdb")); err == nil {
		return legacy
	}
	return data
}

// Control is the control database, for the command line.
func (s *Server) Control() *control.Store { return s.control }

// Close commits what is queued and closes every file.
func (s *Server) Close() error {
	return errors.Join(s.warehouse.Close(), s.control.Close())
}

// HTTP wraps the handler with timeouts.
func (s *Server) HTTP() *http.Server {
	return &http.Server{
		Handler: s.Handler(), ReadHeaderTimeout: headerTimeout, ReadTimeout: readTimeout, IdleTimeout: idleTimeout,
		ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
}

// Handler routes every request.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.Document)
	})
	s.routeIngest(mux)
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "there is nothing here")
	})
	s.routeOAuth(mux)
	s.routeMCP(mux)

	private := http.NewServeMux()
	s.routeAuth(private)
	s.routeProjects(private)
	s.routeTeam(private)
	s.routeClients(private)
	s.routeReports(private)
	s.routeTokens(private)
	private.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "there is nothing here")
	})
	// The dashboard's cookie is only good for its own pages.
	mux.Handle("/api/", http.NewCrossOriginProtection().Handler(private))
	mux.Handle("/", s.dashboard())
	return secure(mux)
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; "+
				"base-uri 'none'; form-action 'self'")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

// dashboard serves the built page, and the page itself for every route inside it.
func (s *Server) dashboard() http.Handler {
	files := http.FileServerFS(s.options.Assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, http.StatusMethodNotAllowed, "only GET works here")
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		if info, err := fs.Stat(s.options.Assets, path); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, s.options.Assets, "index.html")
	})
}

// caller is the address a request came from, for rate limits only.
func (s *Server) caller(r *http.Request) string {
	if s.options.TrustProxy {
		forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if last := strings.TrimSpace(forwarded[len(forwarded)-1]); last != "" {
			return last
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// problem is an error the caller may read.
type problem struct {
	status  int
	message string
}

func (p *problem) Error() string { return p.message }

func refuse(status int, format string, args ...any) error {
	return &problem{status, fmt.Sprintf(format, args...)}
}

// handle runs a handler that returns what to answer.
func (s *Server) handle(next func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxAPIBody)
		answer, err := next(w, r)
		if err != nil {
			s.answerError(w, r, err)
			return
		}
		respond(w, answer)
	}
}

func (s *Server) answerError(w http.ResponseWriter, r *http.Request, err error) {
	var known *problem
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &known):
		fail(w, known.status, known.message)
	case errors.As(err, &tooLarge):
		fail(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the request is larger than %d bytes", tooLarge.Limit))
	case errors.Is(err, control.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, control.ErrTaken), errors.Is(err, control.ErrLastOwner):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, warehouse.ErrBusy), errors.Is(err, warehouse.ErrClosed):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "busy, try again")
	case errors.Is(err, context.Canceled):
		// Nobody is listening any more.
	default:
		s.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "route", r.Pattern, "error", err)
		fail(w, http.StatusInternalServerError, "something went wrong")
	}
}

func respond(w http.ResponseWriter, answer any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	// The connection may be gone; there is nobody to tell.
	_ = json.NewEncoder(w).Encode(answer)
}

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(openapi.Refusal{Error: message})
}

// decode reads a request's JSON body into a value.
func decode[T any](r *http.Request) (T, error) {
	var into T
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&into); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return into, err
		}
		return into, refuse(http.StatusBadRequest, "the body is not the JSON expected here: %v", err)
	}
	return into, nil
}

type done struct{}

// Maintain sweeps what expired and makes the nightly backups, until the context ends.
func (s *Server) Maintain(ctx context.Context) {
	const every = 10 * time.Minute
	const backupHour = 3
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var backedUp string
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.limits.sweep()
			if err := s.control.Sweep(ctx); err != nil {
				s.log.ErrorContext(ctx, "sweep failed", "error", err)
			}
			today := now.UTC().Format(time.DateOnly)
			if now.UTC().Hour() != backupHour || backedUp == today {
				continue
			}
			if _, err := s.Backup(ctx); err != nil {
				s.log.ErrorContext(ctx, "backup failed", "error", err)
				continue
			}
			backedUp = today
		}
	}
}

// Backup copies both databases next to themselves and returns the copies' paths.
func (s *Server) Backup(ctx context.Context) ([]string, error) {
	controlPath := filepath.Join(s.options.Data, "control.backup.sqlite")
	if err := s.control.Backup(ctx, controlPath); err != nil {
		return nil, err
	}
	eventsPath, err := s.warehouse.Backup(ctx)
	if err != nil {
		return nil, fmt.Errorf("back up events: %w", err)
	}
	return []string{controlPath, eventsPath}, nil
}
