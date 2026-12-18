// Package e2e drives the real binary over HTTP.
package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
)

const (
	startTimeout = 20 * time.Second
	base         = "http://localhost:8790"
)

var binary string

func TestMain(m *testing.M) {
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	directory, err := os.MkdirTemp("", "duckfunnel-e2e-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(directory)
	binary = filepath.Join(directory, "duckfunnel")
	build := exec.CommandContext(context.Background(), "go", "build", "-o", binary, "../cmd/duckfunnel")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		panic(fmt.Errorf("build duckfunnel: %w", err))
	}
	return m.Run()
}

// server is one running duckfunnel with its own data.
type server struct {
	t       *testing.T
	data    string
	address string
	process *exec.Cmd
	// more are serve's flags past the ones every server has.
	more []string
}

func newServer(t *testing.T, more ...string) *server {
	t.Helper()
	s := &server{t: t, data: t.TempDir(), more: more}
	s.start()
	t.Cleanup(func() { s.stop(syscall.SIGTERM) })
	return s
}

func (s *server) start() {
	s.t.Helper()
	s.process = exec.CommandContext(context.Background(), binary, append([]string{
		"serve", "--data", s.data,
		"--base", base, "--listen", "127.0.0.1:0", "--trust-proxy",
	}, s.more...)...)
	logs, err := s.process.StderrPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.process.Start(); err != nil {
		s.t.Fatal(err)
	}
	lines, found := bufio.NewScanner(logs), make(chan string, 1)
	go func() {
		for lines.Scan() {
			var line struct{ Msg, Address, Error string }
			if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
				fmt.Fprintln(os.Stderr, lines.Text())
				continue
			}
			switch {
			case line.Address != "":
				found <- line.Address
			case line.Error != "":
				fmt.Fprintln(os.Stderr, lines.Text())
			}
		}
	}()
	select {
	case s.address = <-found:
	case <-time.After(startTimeout):
		s.t.Fatal("the server did not start")
	}
}

func (s *server) stop(signal os.Signal) {
	s.t.Helper()
	if err := s.process.Process.Signal(signal); err != nil {
		s.t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := s.process.Wait(); err != nil && !errors.As(err, &exit) {
		s.t.Fatal(err)
	}
}

// admin runs a command next to the server, as someone with a shell on the machine.
func (s *server) admin(args ...string) string {
	s.t.Helper()
	return s.adminWith("", args...)
}

func (s *server) adminWith(input string, args ...string) string {
	s.t.Helper()
	command := exec.CommandContext(s.t.Context(), binary, append(args, "--data", s.data)...)
	command.Stdin = strings.NewReader(input)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		s.t.Fatalf("%v: %v", args, err)
	}
	return strings.TrimSpace(string(output))
}

func (s *server) name(title string) {
	s.t.Helper()
	s.admin("name", "--name", title)
}

type credentials struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

func (s *server) client(name, kind string, events ...string) credentials {
	s.t.Helper()
	made := s.admin("client", "--name", name, "--kind", kind, "--events", strings.Join(events, ","))
	return parse[credentials](s.t, []byte(made))
}

func parse[T any](t *testing.T, text []byte) T {
	t.Helper()
	var into T
	if err := json.Unmarshal(text, &into); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return into
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (s *server) do(jar http.CookieJar, method, path string, header http.Header, body any) answer {
	s.t.Helper()
	var reader io.Reader
	switch each := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(each)
	default:
		text, err := json.Marshal(each)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(text)
	}
	request, err := http.NewRequestWithContext(s.t.Context(), method, "http://"+s.address+path, reader)
	if err != nil {
		s.t.Fatal(err)
	}
	maps.Copy(request.Header, header)
	// As a proxy in front passes on the host the caller asked for.
	if host := header.Get("Host"); host != "" {
		request.Host = host
	}
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return answer{response.StatusCode, response.Header, text}
}

type object = map[string]any

func (s *server) send(from credentials, path string, body any) answer {
	s.t.Helper()
	request := http.Header{}
	basic := &http.Request{Header: request}
	basic.SetBasicAuth(from.ID, from.Secret)
	return s.do(nil, http.MethodPost, path, request, body)
}

var sent int

// events stores events and fails the test unless all of them are new.
func (s *server) events(from credentials, events ...object) {
	s.t.Helper()
	for _, each := range events {
		if each["id"] == nil {
			sent++
			each["id"] = fmt.Sprintf("event-%d", sent)
		}
	}
	got := s.send(from, "/v1/in", object{"events": events})
	if got.status != http.StatusOK {
		s.t.Fatalf("events: %d %s", got.status, got.body)
	}
	stored := parse[struct{ Accepted int }](s.t, got.body)
	if stored.Accepted != len(events) {
		s.t.Fatalf("events: %d of %d accepted: %s", stored.Accepted, len(events), got.body)
	}
}

// browser is a person's browser, with a passkey once they made one.
type browser struct {
	*server

	jar       http.CookieJar
	passkeys  virtualwebauthn.Authenticator
	party     virtualwebauthn.RelyingParty
	passkey   *virtualwebauthn.Credential
	candidate *virtualwebauthn.Credential
}

func (s *server) browser() *browser {
	s.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return &browser{
		server: s, jar: jar, passkeys: virtualwebauthn.NewAuthenticator(),
		party: virtualwebauthn.RelyingParty{ID: "localhost", Name: "duckfunnel", Origin: base},
	}
}

func (b *browser) get(path string) answer {
	b.t.Helper()
	return b.do(b.jar, http.MethodGet, path, nil, nil)
}

func (b *browser) post(path string, body any) answer {
	b.t.Helper()
	return b.do(b.jar, http.MethodPost, path, nil, body)
}

// read gets a report and fails the test unless it answers.
func read[T any](b *browser, path string) T {
	b.t.Helper()
	got := b.get(path)
	if got.status != http.StatusOK {
		b.t.Fatalf("%s: %d %s", path, got.status, got.body)
	}
	return parse[T](b.t, got.body)
}

func linkPath(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token, found := strings.CutPrefix(parsed.Path, "/join/")
	if !found {
		t.Fatalf("link %q is not a join link", link)
	}
	return "/api/links/" + token
}

type ceremony struct {
	Ceremony string          `json:"ceremony"`
	Options  json.RawMessage `json:"options"`
}

// begin starts making a passkey for a link and returns what the browser would send to finish.
func (b *browser) begin(link, name string) object {
	b.t.Helper()
	got := b.post(linkPath(b.t, link)+"/start", object{"name": name})
	if got.status != http.StatusOK {
		b.t.Fatalf("start link: %d %s", got.status, got.body)
	}
	started := parse[ceremony](b.t, got.body)
	options, err := virtualwebauthn.ParseAttestationOptions(`{"publicKey":` + string(started.Options) + `}`)
	if err != nil {
		b.t.Fatal(err)
	}
	made := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	b.candidate = &made
	b.passkeys.Options.UserHandle = []byte(options.UserID)
	response := virtualwebauthn.CreateAttestationResponse(b.party, b.passkeys, made, *options)
	return object{"ceremony": started.Ceremony, "credential": json.RawMessage(response)}
}

// join makes a passkey from a link, and so signs in.
func (b *browser) join(link, name string) answer {
	b.t.Helper()
	got := b.post(linkPath(b.t, link)+"/finish", b.begin(link, name))
	if got.status == http.StatusOK {
		b.passkey = b.candidate
		b.passkeys.AddCredential(*b.passkey)
	}
	return got
}

func (b *browser) signIn() answer {
	b.t.Helper()
	got := b.post("/api/sign-in/start", object{})
	if got.status != http.StatusOK {
		b.t.Fatalf("start sign-in: %d %s", got.status, got.body)
	}
	started := parse[ceremony](b.t, got.body)
	options, err := virtualwebauthn.ParseAssertionOptions(`{"publicKey":` + string(started.Options) + `}`)
	if err != nil {
		b.t.Fatal(err)
	}
	response := virtualwebauthn.CreateAssertionResponse(b.party, b.passkeys, *b.passkey, *options)
	return b.post("/api/sign-in/finish", object{"ceremony": started.Ceremony, "credential": json.RawMessage(response)})
}

// owner is a signed-in owner of the project.
func (s *server) owner() *browser {
	s.t.Helper()
	s.name("The shop")
	someone := s.browser()
	if got := someone.join(s.admin("invite", "--base", base), "Olive"); got.status != http.StatusOK {
		s.t.Fatalf("join: %d %s", got.status, got.body)
	}
	return someone
}

func expect[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func expectJSON(t *testing.T, what string, got any, want string) {
	t.Helper()
	text, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != want {
		t.Errorf("%s:\n got %s\nwant %s", what, text, want)
	}
}
