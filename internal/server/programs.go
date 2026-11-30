package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
)

const (
	programTimeout = 5 * time.Second
	programBytes   = 64 << 10
	programLife    = 10 * time.Minute
	maxPrograms    = 200
	maxRedirects   = 10
	maxRedirect    = 2000
)

// programs reads the metadata documents that OAuth clients publish at their own ID, a URL.
type programs struct {
	http  *http.Client
	mu    sync.Mutex
	cache map[string]cachedProgram
}

type cachedProgram struct {
	client control.OAuthClient
	until  time.Time
}

func newPrograms(outbound *http.Client) *programs {
	return &programs{http: outbound, cache: map[string]cachedProgram{}}
}

// NewOutbound makes an HTTP client that only reaches the public internet: someone else chooses its URLs.
func NewOutbound() *http.Client {
	dialer := &net.Dialer{Timeout: programTimeout, Control: publicOnly}
	return &http.Client{
		Timeout: programTimeout,
		Transport: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: programTimeout, DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// publicOnly refuses an address inside the machine or its network, after the name is resolved.
func publicOnly(_, address string, _ syscall.RawConn) error {
	found, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("address %q: %w", address, err)
	}
	ip := found.Addr().Unmap()
	shared := netip.MustParsePrefix("100.64.0.0/10")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || shared.Contains(ip) {
		return fmt.Errorf("address %q is not on the public internet", address)
	}
	return nil
}

// program is who an OAuth client ID names: a registered one, or a document at that URL.
func (s *Server) program(ctx context.Context, id string) (*control.OAuthClient, error) {
	if !strings.HasPrefix(id, "https://") {
		client, err := s.control.OAuthClient(ctx, id)
		if errors.Is(err, control.ErrNotFound) {
			return nil, refuse(http.StatusBadRequest, "client_id is not known here")
		}
		return client, err
	}
	client, err := s.programs.read(ctx, id)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "client_id %q: %v", cut(id, maxPath), err)
	}
	return client, nil
}

func (p *programs) read(ctx context.Context, id string) (*control.OAuthClient, error) {
	p.mu.Lock()
	found, ok := p.cache[id]
	p.mu.Unlock()
	if ok && time.Now().Before(found.until) {
		return &found.client, nil
	}
	client, err := p.fetch(ctx, id)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.cache) >= maxPrograms {
		clear(p.cache)
	}
	p.cache[id] = cachedProgram{*client, time.Now().Add(programLife)}
	return client, nil
}

type programDocument struct {
	ID        string   `json:"client_id"`
	Name      string   `json:"client_name"`
	Redirects []string `json:"redirect_uris"`
}

func (p *programs) fetch(ctx context.Context, id string) (*control.OAuthClient, error) {
	location, err := url.Parse(id)
	if err != nil || location.Path == "" || location.Path == "/" || location.Fragment != "" || location.User != nil {
		return nil, errors.New("it is not the URL of a document")
	}
	//nolint:gosec // The URL is someone else's; the client's dialer only reaches the public internet.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return nil, errors.New("it is not a URL")
	}
	request.Header.Set("Accept", "application/json")
	response, err := p.http.Do(request) //nolint:gosec // See above.
	if err != nil {
		return nil, errors.New("its document cannot be fetched")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("its document answered %d", response.StatusCode)
	}
	var document programDocument
	if err := json.NewDecoder(io.LimitReader(response.Body, programBytes)).Decode(&document); err != nil {
		return nil, errors.New("its document is not JSON")
	}
	if document.ID != id {
		return nil, errors.New("its document is about another client_id")
	}
	if err := validRedirects(document.Redirects); err != nil {
		return nil, err
	}
	name := programName(document.Name, location.Host)
	return &control.OAuthClient{ID: id, Name: name, Redirects: document.Redirects}, nil
}

func programName(name, fallback string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return fallback
	}
	return cut(name, maxName)
}

func validRedirects(redirects []string) error {
	if len(redirects) == 0 || len(redirects) > maxRedirects {
		return fmt.Errorf("redirect_uris: %d must be 1 to %d", len(redirects), maxRedirects)
	}
	for _, each := range redirects {
		if !validRedirect(each) {
			return fmt.Errorf("redirect_uri %q must be https, or http on this computer", cut(each, maxPath))
		}
	}
	return nil
}

// validRedirect keeps out schemes a browser would run, such as javascript.
func validRedirect(text string) bool {
	parsed, err := url.Parse(text)
	if err != nil || len(text) > maxRedirect || parsed.Fragment != "" || parsed.User != nil {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return parsed.Host != ""
	case "http":
		return isLoopback(parsed)
	case "cursor", "vscode", "vscode-insiders", "claude":
		return true
	default:
		return false
	}
}

func isLoopback(parsed *url.URL) bool {
	return slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, parsed.Hostname())
}

// redirectAllowed compares exactly, but for the port of a program on the same computer, which it picks as it starts.
func redirectAllowed(client *control.OAuthClient, redirect string) bool {
	if !validRedirect(redirect) {
		return false
	}
	asked, err := url.Parse(redirect)
	if err != nil {
		return false
	}
	for _, each := range client.Redirects {
		if each == redirect {
			return true
		}
		known, err := url.Parse(each)
		if err != nil || known.Scheme != "http" || asked.Scheme != "http" || !isLoopback(known) {
			continue
		}
		if known.Hostname() == asked.Hostname() && known.EscapedPath() == asked.EscapedPath() &&
			known.RawQuery == asked.RawQuery {
			return true
		}
	}
	return false
}
