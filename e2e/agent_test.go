package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	verifier = "a-verifier-that-is-long-enough-for-the-specification-0123456789"
	callback = "http://127.0.0.1:4000/callback"
)

func challenge() string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type issued struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

func (s *server) form(path string, values url.Values) answer {
	s.t.Helper()
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	return s.do(nil, http.MethodPost, path, header, values.Encode())
}

// connect lets a program in, the way claude.ai does.
func (b *browser) connect() (string, issued) {
	b.t.Helper()
	registered := b.do(nil, http.MethodPost, "/oauth/register", nil,
		object{"client_name": "An agent", "redirect_uris": []string{"http://127.0.0.1/callback"}})
	client := parse[struct {
		ID string `json:"client_id"`
	}](b.t, registered.body).ID
	code := b.approve(client, true).Get("code")
	got := b.form("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {callback}, "code_verifier": {verifier},
	})
	if got.status != http.StatusOK {
		b.t.Fatalf("token: %d %s", got.status, got.body)
	}
	return client, parse[issued](b.t, got.body)
}

func authorize(client string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {callback}, "state": {"s1"},
		"code_challenge": {challenge()}, "code_challenge_method": {"S256"}, "resource": {base + "/mcp"},
	}
}

func (b *browser) approve(client string, allow bool) url.Values {
	b.t.Helper()
	got := b.post("/api/oauth/approve", object{"query": authorize(client).Encode(), "allow": allow})
	if got.status != http.StatusOK {
		b.t.Fatalf("approve: %d %s", got.status, got.body)
	}
	back, err := url.Parse(parse[struct{ URL string }](b.t, got.body).URL)
	if err != nil {
		b.t.Fatal(err)
	}
	expect(b.t, "state", back.Query().Get("state"), "s1")
	expect(b.t, "issuer", back.Query().Get("iss"), base)
	return back.Query()
}

type bearer struct {
	token string
}

func (b bearer) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(request)
}

func (s *server) agent(token string) *mcp.ClientSession {
	s.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil)
	connected, err := client.Connect(s.t.Context(), &mcp.StreamableClientTransport{
		Endpoint: "http://" + s.address + "/mcp", HTTPClient: &http.Client{Transport: bearer{token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = connected.Close() })
	return connected
}

// call uses a tool and returns its answer, and whether it is an error.
func call(t *testing.T, agent *mcp.ClientSession, tool string, arguments object) (string, bool) {
	t.Helper()
	got, err := agent.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	text, ok := got.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s answered %T", tool, got.Content[0])
	}
	return text.Text, got.IsError
}

func query(t *testing.T, agent *mcp.ClientSession, sql string) (string, bool) {
	t.Helper()
	text, failed := call(t, agent, "query", object{"sql": sql})
	if failed {
		return text, true
	}
	rows, err := json.Marshal(parse[struct{ Rows [][]any }](t, []byte(text)).Rows)
	if err != nil {
		t.Fatal(err)
	}
	return string(rows), false
}

func TestAgentConnectsThroughOAuth(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend, object{"name": "signed_up", "account": "a1", "time": "2026-11-03T10:00:00Z"})

	got := s.do(nil, http.MethodPost, "/mcp", nil, object{})
	expect(t, "without a token", got.status, http.StatusUnauthorized)
	expect(t, "where to get one", strings.Contains(got.header.Get("WWW-Authenticate"),
		base+"/.well-known/oauth-protected-resource/mcp"), true)
	resource := parse[struct {
		Servers []string `json:"authorization_servers"`
	}](t, s.do(nil, http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil, nil).body)
	expectJSON(t, "its authorization servers", resource.Servers, `["`+base+`"]`)
	metadata := parse[map[string]any](t,
		s.do(nil, http.MethodGet, "/.well-known/oauth-authorization-server", nil, nil).body)
	expectJSON(t, "programs with a document", metadata["client_id_metadata_document_supported"], "true")
	_, keys := metadata["jwks_uri"]
	expect(t, "a key set it doesn't have", keys, false)

	client, first := s.owner.connect()
	agent := s.agent(first.Access)
	tools, err := agent.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	expectJSON(t, "tools", names,
		`["active","attribution","events","funnel","online","overview","project","query","retention"]`)
	for _, tool := range names {
		arguments := object{}
		if tool == "query" {
			arguments["sql"] = `SELECT "name", count(*) FROM events GROUP BY 1`
		}
		if text, failed := call(t, agent, tool, arguments); failed {
			t.Errorf("%s: %s", tool, text)
		}
	}
	s.events(s.web, visit("v1", time.Now().UTC().Format(time.RFC3339), "https://shop.test/", "https://github.com/"))
	text, failed := call(t, agent, "attribution", object{})
	expect(t, "attribution is refused", failed, false)
	expectJSON(t, "the links behind each origin", parse[linked](t, []byte(text)).Rows, `[{"origin":"referral",`+
		`"links":[{"channel":"referral","people":[1,0,0,0],"referrer":"github.com","revenue":[]}]}]`)

	refreshed := s.form("/oauth/token",
		url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.Refresh}, "client_id": {client}})
	expect(t, "refresh", refreshed.status, http.StatusOK)
	second := parse[issued](t, refreshed.body)
	header := func(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }
	got = s.do(nil, http.MethodPost, "/mcp", header(first.Access), object{})
	expect(t, "the token before", got.status, http.StatusUnauthorized)
	s.form("/oauth/revoke", url.Values{"token": {second.Refresh}})
	got = s.do(nil, http.MethodPost, "/mcp", header(second.Access), object{})
	expect(t, "a revoked token", got.status, http.StatusUnauthorized)
}

// An agent may connect at another origin, which it names the connection after; people still sign in at the base.
func TestAgentConnectsAtAnotherOrigin(t *testing.T) {
	t.Parallel()
	const agents = "http://agents.localhost:8790"
	s := newServer(t, "--mcp-origin", agents)
	owner := s.owner()
	at := func(more http.Header) http.Header {
		header := http.Header{"Host": {"agents.localhost:8790"}}
		maps.Copy(header, more)
		return header
	}
	type protected struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}

	got := s.do(nil, http.MethodPost, "/mcp", at(nil), object{})
	expect(t, "without a token", got.status, http.StatusUnauthorized)
	expect(t, "where to get one", strings.Contains(got.header.Get("WWW-Authenticate"),
		`resource_metadata="`+agents+`/.well-known/oauth-protected-resource/mcp"`), true)
	there := parse[protected](t, s.do(nil, http.MethodGet, "/.well-known/oauth-protected-resource/mcp", at(nil), nil).body)
	expectJSON(t, "the resource there", there, `{"resource":"`+agents+`/mcp","authorization_servers":["`+base+`"]}`)
	here := parse[protected](t, s.do(nil, http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil, nil).body)
	expectJSON(t, "the resource at the base", here, `{"resource":"`+base+`/mcp","authorization_servers":["`+base+`"]}`)

	client, _ := owner.connect()
	values := authorize(client)
	values.Set("resource", agents+"/mcp")
	approved := owner.post("/api/oauth/approve", object{"query": values.Encode(), "allow": true})
	expect(t, "approving it for the other origin", approved.status, http.StatusOK)
	back, err := url.Parse(parse[struct{ URL string }](t, approved.body).URL)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "issuer", back.Query().Get("iss"), base)
	token := s.form("/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {client},
		"redirect_uri": {callback}, "code_verifier": {verifier},
	})
	expect(t, "token", token.status, http.StatusOK)
	got = s.do(nil, http.MethodPost, "/mcp", at(http.Header{
		"Authorization": {"Bearer " + parse[issued](t, token.body).Access},
		"Accept":        {"application/json, text/event-stream"}, "Content-Type": {"application/json"},
	}), object{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": object{
		"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": "e2e", "version": "1"},
	}})
	expect(t, "the MCP there", got.status, http.StatusOK)
}

// A code is good once, for the program that asked, with its proof; and only goes where the program said.
func TestOAuthRefuses(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner()
	client, _ := owner.connect()
	form := func(change url.Values) url.Values {
		values := url.Values{
			"grant_type": {"authorization_code"}, "code": {owner.approve(client, true).Get("code")}, "client_id": {client},
			"redirect_uri": {callback}, "code_verifier": {verifier},
		}
		maps.Copy(values, change)
		return values
	}
	for what, change := range map[string]url.Values{
		"a wrong proof":    {"code_verifier": {"wrong"}},
		"another program":  {"client_id": {"dfc_other"}},
		"another redirect": {"redirect_uri": {"http://127.0.0.1:4001/callback"}},
	} {
		expect(t, what, s.form("/oauth/token", form(change)).status, http.StatusBadRequest)
	}
	good := form(nil)
	expect(t, "the right one", s.form("/oauth/token", good).status, http.StatusOK)
	expect(t, "the right one again", s.form("/oauth/token", good).status, http.StatusBadRequest)
	expect(t, "a no", owner.approve(client, false).Get("error"), "access_denied")

	for what, change := range map[string]url.Values{
		"a redirect it did not register": {"redirect_uri": {"https://evil.test/callback"}},
		"a script for a redirect":        {"redirect_uri": {"javascript:alert(1)"}},
		"a plain challenge":              {"code_challenge_method": {"plain"}},
		"another server":                 {"resource": {"https://evil.test/mcp"}},
		"a document inside the network":  {"client_id": {"https://127.0.0.1/client.json"}},
	} {
		values := authorize(client)
		maps.Copy(values, change)
		got := owner.post("/api/oauth/approve", object{"query": values.Encode(), "allow": true})
		expect(t, what, got.status, http.StatusBadRequest)
	}
	registered := s.do(nil, http.MethodPost, "/oauth/register", nil,
		object{"client_name": "Evil", "redirect_uris": []string{"javascript:alert(1)"}})
	expect(t, "registering a script", registered.status, http.StatusBadRequest)
}

// An agent's SQL reads the project's events, and nothing else on the machine.
func TestAgentSQL(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.web, visit("v1", "2026-11-01T10:00:00Z", "https://shop.test/?utm_source=newsletter", ""))
	s.events(s.backend, object{
		"name": "paid", "account": "secret-account", "visitor": "v1", "email": "ann@example.com", "amount": 900,
		"currency": "usd", "time": "2026-11-02T10:00:00Z", "properties": object{"plan": "pro"},
	})
	token := parse[struct{ Token string }](t, []byte(s.admin("token", "--name", "a script"))).Token
	agent := s.agent(token)

	rows, _ := query(t, agent, `
		SELECT p.utm_source, e.amount, e.properties ->> 'plan', e."time"::DATE
		FROM events AS e JOIN people AS p USING (person) WHERE e."name" = 'paid'`)
	expect(t, "a question across both tables", rows, `[["newsletter",900,"pro","2026-11-02"]]`)

	secret := filepath.Join(s.data, "control.sqlite")
	for _, sql := range []string{
		"DELETE FROM events",
		"SELECT 1; DELETE FROM events",
		"COMMIT; DROP TABLE events",
		"WITH gone AS (DELETE FROM events RETURNING 1) SELECT * FROM gone",
		"SELECT * FROM read_text('" + secret + "')",
		"SELECT * FROM glob('/*')",
		"SELECT * FROM '/etc/passwd'",
		"ATTACH '" + secret + "' AS control",
		"COPY events TO '" + filepath.Join(s.data, "stolen.csv") + "'",
		"SET enable_external_access = true",
		"INSTALL httpfs",
		"LOAD httpfs",
		"SELECT getenv('HOME')",
		"EXPORT DATABASE '" + filepath.Join(s.data, "stolen") + "'",
	} {
		if text, failed := query(t, agent, sql); !failed && text != "[[null]]" && text != `[[""]]` {
			t.Errorf("%s answered %s", sql, text)
		}
	}
	for _, name := range []string{"stolen.csv", "stolen"} {
		if _, err := os.Stat(filepath.Join(s.data, name)); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	rows, _ = query(t, agent, "SELECT count(*) FROM events")
	expect(t, "the events after all that", rows, "[[2]]")

	for _, table := range []string{"aliases", "merges"} {
		_, failed := query(t, agent, "FROM "+table)
		expect(t, "reading "+table, failed, true)
	}
	everything, _ := query(t, agent,
		"SELECT to_json(e)::VARCHAR, to_json(p)::VARCHAR FROM events AS e, people AS p")
	expect(t, "accounts are not there", strings.Contains(everything, "secret-account"), false)

	started := time.Now()
	_, failed := query(t, agent, "SELECT count(*) FROM range(1000000) AS a, range(1000000) AS b")
	expect(t, "a query without end", failed, true)
	if took := time.Since(started); took > 25*time.Second {
		t.Errorf("a query without end took %s", took)
	}
	rows, _ = query(t, agent, "SELECT i FROM range(5000) AS r(i)")
	expect(t, "rows of a long answer", len(parse[[][]int](t, []byte(rows))), 1000)
}

// Claude Code asks to hear when the tools change, and would hold its stream open for as long as it runs.
func TestStopsWhileAnAgentListens(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, token := s.owner.connect()
	const version, method = "2026-07-28", "subscriptions/listen"
	body, err := json.Marshal(object{"jsonrpc": "2.0", "id": 1, "method": method, "params": object{
		"notifications": object{"toolsListChanged": true},
		"_meta": object{
			mcp.MetaKeyProtocolVersion:    version,
			mcp.MetaKeyClientInfo:         object{"name": "e2e", "version": "1"},
			mcp.MetaKeyClientCapabilities: object{},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+s.address+"/mcp",
		bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header = http.Header{
		"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"},
		"Mcp-Protocol-Version": {version}, "Mcp-Method": {method},
	}
	agent := &http.Client{Transport: bearer{token.Access}}
	response, err := agent.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	expect(t, "listening", response.StatusCode, http.StatusOK)

	asked := time.Now()
	s.stop(syscall.SIGTERM)
	took := time.Since(asked)
	expect(t, "exit code", s.process.ProcessState.ExitCode(), 0)
	// Caddy holds requests for ten seconds while the server restarts.
	if took > 5*time.Second {
		t.Errorf("stopping took %s", took)
	}
	s.start()
}

// A forgotten person is gone from what agents read, at once.
func TestForgottenPeopleLeaveTheSnapshot(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend, object{"name": "signed_up", "account": "a1"}, object{"name": "signed_up", "account": "a2"})
	agent := s.agent(parse[struct{ Token string }](t, []byte(s.admin("token", "--name", "x"))).Token)
	rows, _ := query(t, agent, "SELECT count(*) FROM people")
	expect(t, "people", rows, "[[2]]")
	s.send(s.backend, "/v1/forget", object{"account": "a1"})
	rows, _ = query(t, agent, "SELECT count(*) FROM people")
	expect(t, "people after", rows, "[[1]]")
}

// A backup is a whole, usable copy, and an existing projects/<id> layout keeps working.
func TestBackup(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend, object{"name": "signed_up", "account": "a1"})
	projectID := read[struct{ Project struct{ ID string } }](s.owner, "/api/session").Project.ID
	if err := s.process.Process.Signal(backupSignal); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(s.data, "backups", "events.duckdb")
	ctx, cancel := context.WithTimeout(t.Context(), startTimeout)
	defer cancel()
	for {
		if _, err := os.Stat(backupPath); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("no backup was made")
		}
		time.Sleep(20 * time.Millisecond)
	}

	restored := &server{t: t, data: t.TempDir()}
	restore(t, filepath.Join(s.data, "control.backup.sqlite"), filepath.Join(restored.data, "control.sqlite"))
	restore(t, backupPath, filepath.Join(restored.data, "events.duckdb"))
	restored.start()
	t.Cleanup(func() { restored.stop(os.Interrupt) })
	s.owner.server = restored
	expect(t, "events", len((&shop{server: restored, owner: s.owner}).person("a1").Events), 1)
	restored.events(s.backend, object{"name": "paid", "account": "a1", "amount": 900, "currency": "usd"})

	legacy := &server{t: t, data: t.TempDir()}
	restore(t, filepath.Join(s.data, "control.backup.sqlite"), filepath.Join(legacy.data, "control.sqlite"))
	restore(t, backupPath, filepath.Join(legacy.data, "projects", projectID, "events.duckdb"))
	legacy.start()
	t.Cleanup(func() { legacy.stop(os.Interrupt) })
	s.owner.server = legacy
	expect(t, "legacy events", len((&shop{server: legacy, owner: s.owner}).person("a1").Events), 1)
}

func restore(t *testing.T, from, to string) {
	t.Helper()
	text, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, text, 0o600); err != nil {
		t.Fatal(fmt.Errorf("restore %s: %w", to, err))
	}
}
