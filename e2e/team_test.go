package e2e_test

import (
	"net/http"
	"strings"
	"testing"
)

type session struct {
	User     *struct{ Name string }
	Projects []struct{ Slug, Role string }
}

func (b *browser) invite(project, role string) string {
	b.t.Helper()
	got := b.post("/api/projects/"+project+"/invites", object{"role": role, "label": "a friend"})
	if got.status != http.StatusOK {
		b.t.Fatalf("invite: %d %s", got.status, got.body)
	}
	return parse[struct{ URL string }](b.t, got.body).URL
}

// A friend gets a link, makes a passkey with it, and can come back with the passkey alone.
func TestInviteBecomesAPasskey(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner("shop")
	link := owner.invite("shop", "viewer")

	friend := s.browser()
	expectJSON(t, "what the link says", read[struct{ Kind, Project, Role string }](friend, linkPath(t, link)),
		`{"Kind":"invite","Project":"The shop","Role":"viewer"}`)
	expect(t, "join", friend.join(link, "Fred").status, http.StatusOK)
	expectJSON(t, "who they are", read[session](friend, "/api/session"),
		`{"User":{"Name":"Fred"},"Projects":[{"Slug":"shop","Role":"viewer"}]}`)

	stranger := s.browser()
	got := stranger.get(linkPath(t, link))
	expect(t, "the same link again", got.status, http.StatusNotFound)

	expect(t, "sign out", friend.post("/api/sign-out", object{}).status, http.StatusOK)
	expect(t, "reports when signed out", friend.get("/api/projects/shop/overview").status, http.StatusUnauthorized)
	expect(t, "sign in", friend.signIn().status, http.StatusOK)
	expect(t, "reports", friend.get("/api/projects/shop/overview").status, http.StatusOK)

	for _, path := range []string{"team", "clients"} {
		expect(t, "a viewer's "+path, friend.get("/api/projects/shop/"+path).status, http.StatusForbidden)
	}
	got = friend.post("/api/projects/shop/invites", object{"role": "viewer"})
	expect(t, "a viewer's invite", got.status, http.StatusForbidden)
	got = friend.post("/api/projects", object{"slug": "other", "name": "Other"})
	expect(t, "a viewer's own project", got.status, http.StatusForbidden)
}

// A link opens only what it was made for.
func TestLinksAreNotInterchangeable(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner("shop")
	mine, theirs := owner.invite("shop", "viewer"), owner.invite("shop", "admin")

	friend := s.browser()
	started := friend.begin(mine, "Fred")
	got := friend.post(linkPath(t, theirs)+"/finish", started)
	expect(t, "a passkey begun with another link", got.status, http.StatusNotFound)
	got = friend.post(linkPath(t, mine)+"/finish", started)
	expect(t, "a ceremony used twice", got.status, http.StatusBadRequest)
	expect(t, "the link still works", friend.join(mine, "Fred").status, http.StatusOK)

	admin := s.browser()
	expect(t, "join as admin", admin.join(theirs, "Ada").status, http.StatusOK)
	got = admin.post("/api/projects/shop/invites", object{"role": "owner"})
	expect(t, "an admin's invite for an owner", got.status, http.StatusForbidden)
}

// A lost passkey is replaced by a link from an owner, or from the server's own shell.
func TestLostPasskey(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner("shop")
	again := s.browser()
	link := s.admin("sign-in", "--base", base, "--project", "shop")
	expect(t, "a link made on the server", again.join(link, "").status, http.StatusOK)
	expect(t, "who they are", read[session](again, "/api/session").User.Name, "Olive")
	expect(t, "the old passkey", owner.signIn().status, http.StatusOK)

	friend := s.browser()
	friend.join(owner.invite("shop", "admin"), "Fred")
	type member struct{ ID, Name string }
	var fred member
	for _, each := range read[struct{ Members []member }](owner, "/api/projects/shop/team").Members {
		if each.Name == "Fred" {
			fred = each
		}
	}
	path := "/api/projects/shop/members/" + fred.ID
	got := owner.post(path+"/link", object{})
	expect(t, "a link for a friend", got.status, http.StatusOK)

	// Once the friend has a project of their own, an owner of this one must not be able to open it.
	s.project("theirs")
	got = friend.post(linkPath(t, s.admin("invite", "--base", base, "--project", "theirs"))+"/join", object{})
	expect(t, "join another project with the same passkey", got.status, http.StatusOK)
	got = owner.post(path+"/link", object{})
	expect(t, "a link that would open someone else's project", got.status, http.StatusForbidden)

	got = owner.do(owner.jar, http.MethodDelete, path, nil, nil)
	expect(t, "remove a friend", got.status, http.StatusOK)
	expect(t, "their reports", friend.get("/api/projects/shop/overview").status, http.StatusNotFound)
	expect(t, "their own project", friend.get("/api/projects/theirs/overview").status, http.StatusOK)
	var olive member
	for _, each := range read[struct{ Members []member }](owner, "/api/projects/shop/team").Members {
		olive = each
	}
	got = owner.do(owner.jar, http.MethodDelete, "/api/projects/shop/members/"+olive.ID, nil, nil)
	expect(t, "the last owner leaving", got.status, http.StatusConflict)
}

// A project has a name and a logo of its own, which is an image and nothing more.
func TestProjectNameAndLogo(t *testing.T) {
	t.Parallel()
	const svg = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8">` +
		`<rect width="8" height="8"/></svg>`
	s := newServer(t)
	owner := s.owner("shop")
	put := func(who *browser, path string, body any) int {
		return who.do(who.jar, http.MethodPut, "/api/projects/shop"+path, nil, body).status
	}
	type project struct {
		Name string
		Logo *string
	}
	mine := func() project { return read[struct{ Projects []project }](owner, "/api/session").Projects[0] }

	expect(t, "rename", put(owner, "", object{"name": " Corner shop "}), http.StatusOK)
	expect(t, "an empty name", put(owner, "", object{"name": " "}), http.StatusBadRequest)
	expect(t, "a name of two lines", put(owner, "", object{"name": "Corner\nshop"}), http.StatusBadRequest)
	expectJSON(t, "before a logo", mine(), `{"Name":"Corner shop","Logo":null}`)
	expect(t, "no logo", owner.get("/api/projects/shop/logo").status, http.StatusNotFound)

	expect(t, "a logo", put(owner, "/logo", object{"svg": svg}), http.StatusOK)
	first := *mine().Logo
	got := owner.get(first)
	expect(t, "the logo", string(got.body), svg)
	expect(t, "its type", got.header.Get("Content-Type"), "image/svg+xml")
	expect(t, "what it may do", strings.Contains(got.header.Get("Content-Security-Policy"), "sandbox"), true)
	expect(t, "a stranger's", s.browser().get(first).status, http.StatusUnauthorized)

	inSVG := func(inside string) string { return strings.Replace(svg, "<rect", inside+"<rect", 1) }
	for what, refused := range map[string]string{
		"a PNG":               "\x89PNG",
		"nothing":             "",
		"a page":              `<html xmlns="http://www.w3.org/1999/xhtml"/>`,
		"half an SVG":         strings.TrimSuffix(svg, "</svg>"),
		"a script":            inSVG(`<script>alert(1)</script>`),
		"a page inside":       inSVG(`<foreignObject/>`),
		"something that runs": inSVG(`<g onload="alert(1)"/>`),
		"a link out":          inSVG(`<image href="https://evil.test/pixel"/>`),
		"entities":            strings.Replace(svg, "<svg", `<!DOCTYPE svg [<!ENTITY a "b">]><svg`, 1),
		"too much":            inSVG("<!--" + strings.Repeat("a", 50_000) + "-->"),
	} {
		expect(t, what, put(owner, "/logo", object{"svg": refused}), http.StatusBadRequest)
	}
	expect(t, "the logo after them all", *mine().Logo, first)

	friend := s.browser()
	friend.join(owner.invite("shop", "viewer"), "Fred")
	expect(t, "a viewer sees it", friend.get(first).status, http.StatusOK)
	expect(t, "a viewer's name", put(friend, "", object{"name": "Fred's"}), http.StatusForbidden)
	expect(t, "a viewer's logo", put(friend, "/logo", object{"svg": svg}), http.StatusForbidden)

	expect(t, "another", put(owner, "/logo", object{"svg": inSVG("<g/>")}), http.StatusOK)
	expect(t, "another's address", *mine().Logo != first, true)
	got = owner.do(owner.jar, http.MethodDelete, "/api/projects/shop/logo", nil, nil)
	expect(t, "take it away", got.status, http.StatusOK)
	expectJSON(t, "after it", mine(), `{"Name":"Corner shop","Logo":null}`)
}

// Another site cannot use someone's session.
func TestOtherSitesAreRefused(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner("shop")
	for _, header := range []http.Header{
		{"Sec-Fetch-Site": {"cross-site"}}, {"Origin": {"https://evil.test"}},
	} {
		got := s.do(owner.jar, http.MethodPost, "/api/projects/shop/invites", header, object{"role": "owner"})
		expect(t, "a request from another site", got.status, http.StatusForbidden)
		got = s.do(owner.jar, http.MethodPost, "/api/oauth/approve", header, object{"query": "", "allow": true})
		expect(t, "an approval from another site", got.status, http.StatusForbidden)
	}
	got := owner.get("/anything/inside")
	expect(t, "framing", got.header.Get("X-Frame-Options"), "DENY")
	expect(t, "reading from ingest", s.do(nil, http.MethodGet, "/v1/events", nil, nil).status, http.StatusNotFound)
	expect(t, "the dashboard answers its own routes", strings.Contains(string(got.body), "<title>"), true)
}

// A client's secret is shown once, can be replaced, and can be taken away.
func TestClients(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	owner := s.owner("shop")
	got := owner.post("/api/projects/shop/clients", object{"name": "web", "kind": "server"})
	expect(t, "make a client", got.status, http.StatusOK)
	web := parse[credentials](t, got.body)
	s.events(web, object{"name": "signed_up", "account": "a1"})

	got = owner.post("/api/projects/shop/clients", object{"name": "web", "kind": "server"})
	expect(t, "the same name", got.status, http.StatusConflict)
	got = owner.post("/api/projects/shop/clients", object{"name": "app", "kind": "public"})
	expect(t, "a public client that may send anything", got.status, http.StatusBadRequest)
	expect(t, "the list tells no secrets",
		strings.Contains(string(owner.get("/api/projects/shop/clients").body), web.Secret), false)

	got = owner.post("/api/projects/shop/clients/"+web.ID+"/rotate", object{})
	replaced := parse[credentials](t, got.body)
	one := object{"events": []object{{"id": "x", "name": "signed_up", "account": "a2"}}}
	expect(t, "the old secret", s.send(web, "/v1/events", one).status, http.StatusUnauthorized)
	expect(t, "the new secret", s.send(replaced, "/v1/events", one).status, http.StatusOK)
	owner.do(owner.jar, http.MethodDelete, "/api/projects/shop/clients/"+web.ID, nil, nil)
	expect(t, "a revoked client", s.send(replaced, "/v1/events", one).status, http.StatusUnauthorized)
}

// Clients are kept in memory for ingest, so what a team changes about one must count from the next event on.
func TestClientChangesCountAtOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.project("other")
	other := s.client("other", "backend", "server")
	try := func(what string, from credentials, want int) {
		t.Helper()
		event := object{"id": what, "name": "played", "install": "i1"}
		expect(t, what, s.send(from, "/v1/events", object{"events": []object{event}}).status, want)
	}
	try("a client", s.backend, http.StatusOK)
	try("a project that was just made", other, http.StatusOK)
	try("another project's client of the same name", credentials{other.ID, s.backend.Secret}, http.StatusUnauthorized)
	try("an ID without a project", credentials{"backend", s.backend.Secret}, http.StatusUnauthorized)

	path := "/api/projects/shop/clients/" + s.backend.ID
	rotated := parse[credentials](t, s.owner.post(path+"/rotate", object{}).body)
	try("the secret from before", s.backend, http.StatusUnauthorized)
	try("the new secret", rotated, http.StatusOK)
	s.owner.do(s.owner.jar, http.MethodDelete, path, nil, nil)
	try("a revoked client", rotated, http.StatusUnauthorized)

	try("an app's event", s.phones, http.StatusOK)
	allowed := s.owner.do(s.owner.jar, http.MethodPut, "/api/projects/shop/clients/"+s.phones.ID, nil, object{
		"events": []string{"app_opened"},
	})
	expect(t, "a shorter list", allowed.status, http.StatusOK)
	try("an event that is no longer on it", s.phones, http.StatusBadRequest)
}

// An owner made on the server signs in with a key, and nobody sees a passkey prompt until someone has a passkey.
func TestOwnerKey(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.project("shop")
	invite := s.admin("invite", "--base", base, "--project", "shop")
	key := s.admin("owner", "--project", "shop")

	stranger := s.browser()
	type door struct{ Passkeys bool }
	expect(t, "a passkey prompt", read[door](stranger, "/api/session").Passkeys, false)
	got := stranger.post("/api/sign-in/start", object{})
	expect(t, "starting with a passkey", got.status, http.StatusNotFound)
	got = stranger.get(linkPath(t, invite))
	expect(t, "an invite from before the key", got.status, http.StatusNotFound)
	for _, wrong := range []string{"", key + "x", strings.ToUpper(key), "owner"} {
		got = stranger.post("/api/sign-in/key", object{"key": wrong})
		expect(t, "a wrong key", got.status, http.StatusUnauthorized)
	}
	expect(t, "reports for a stranger", stranger.get("/api/projects/shop/overview").status, http.StatusUnauthorized)
	expect(t, "being in a search engine", stranger.get("/").header.Get("X-Robots-Tag"), "noindex, nofollow")

	owner := s.browser()
	got = owner.post("/api/sign-in/key", object{"key": key + "\n"})
	expect(t, "sign in", got.status, http.StatusOK)
	expectJSON(t, "who they are", read[session](owner, "/api/session"),
		`{"User":{"Name":"owner"},"Projects":[{"Slug":"shop","Role":"owner"}]}`)
	got = owner.post("/api/tokens", object{"name": "agent"})
	expect(t, "make a token", got.status, http.StatusOK)
	token := http.Header{"Authorization": {"Bearer " + parse[struct{ Token string }](t, got.body).Token}}
	ping := object{"jsonrpc": "2.0", "id": 1, "method": "ping"}
	token.Set("Accept", "application/json, text/event-stream")
	token.Set("Content-Type", "application/json")
	expect(t, "an agent", s.do(nil, http.MethodPost, "/mcp", token, ping).status, http.StatusOK)
	left := owner.invite("shop", "owner")
	got = stranger.post("/api/passkeys", object{})
	expect(t, "a passkey for a stranger", got.status, http.StatusUnauthorized)
	phone := s.browser()
	got = owner.post("/api/passkeys", object{})
	expect(t, "add a passkey", got.status, http.StatusOK)
	expect(t, "make it on a phone", phone.join(parse[struct{ URL string }](t, got.body).URL, "").status, http.StatusOK)
	expect(t, "who the phone is", read[session](phone, "/api/session").User.Name, "owner")
	expect(t, "the phone's passkey", phone.signIn().status, http.StatusOK)

	again := s.admin("owner", "--project", "shop")
	expect(t, "reports with the old key's session", owner.get("/api/projects/shop/overview").status,
		http.StatusUnauthorized)
	expect(t, "the old key's agent", s.do(nil, http.MethodPost, "/mcp", token, ping).status, http.StatusUnauthorized)
	expect(t, "the old key's invite", stranger.get(linkPath(t, left)).status, http.StatusNotFound)
	expect(t, "the old key's phone", phone.get("/api/projects/shop/overview").status, http.StatusUnauthorized)
	expect(t, "the old key's passkey", read[door](stranger, "/api/session").Passkeys, false)
	got = owner.post("/api/sign-in/key", object{"key": key})
	expect(t, "the old key", got.status, http.StatusUnauthorized)
	got = owner.post("/api/sign-in/key", object{"key": again})
	expect(t, "the new key", got.status, http.StatusOK)
	type member struct{ Name, Role string }
	expectJSON(t, "the team", read[struct{ Members []member }](owner, "/api/projects/shop/team").Members,
		`[{"Name":"owner","Role":"owner"}]`)

	friend := s.browser()
	expect(t, "a friend joins", friend.join(owner.invite("shop", "viewer"), "Fred").status, http.StatusOK)
	expect(t, "a passkey prompt once someone has one", read[door](stranger, "/api/session").Passkeys, true)
	expect(t, "a friend signs in", friend.signIn().status, http.StatusOK)
}
