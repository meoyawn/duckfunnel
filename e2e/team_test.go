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
