package e2e_test

import (
	"net/http"
	"net/url"
	"testing"
)

// An app in a browser sends from its own page, on another origin than
// duckfunnel's: browsers ask first, then let the page read the answer.
func TestBrowserApp(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const page = "https://app.shop.test"

	for _, path := range []string{"/v1/in", "/v1/here", "/v1/forget", "/v1/events", "/v1/online"} {
		asked := s.do(nil, http.MethodOptions, path, http.Header{
			"Origin":                         {page},
			"Access-Control-Request-Method":  {"POST"},
			"Access-Control-Request-Headers": {"authorization,content-type"},
		}, nil)
		expect(t, path+" preflight", asked.status, http.StatusNoContent)
		expect(t, path+" any page", asked.header.Get("Access-Control-Allow-Origin"), "*")
		expect(t, path+" posts", asked.header.Get("Access-Control-Allow-Methods"), "POST")
		expect(t, path+" with credentials", asked.header.Get("Access-Control-Allow-Headers"), "Authorization, Content-Type")
	}

	// The system is read from the browser's User-Agent: a browser is none of
	// the systems an app is built for.
	const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/142.0.0.0 Safari/537.36"
	sent := s.send(s.phones, "/v1/here", object{"install": "i1", "user_agent": mac})
	expect(t, "online from a page", sent.status, http.StatusNoContent)
	expect(t, "the page reads it", sent.header.Get("Access-Control-Allow-Origin"), "*")
	expectJSON(t, "its system", read[online](s.owner, "/api/online").Sources,
		`[{"Source":"phones","People":1,"Systems":[{"OS":"macos","People":1}]}]`)

	stored := s.send(s.phones, "/v1/in", object{"events": []object{{"id": "in-1", "name": "app_opened", "install": "i1"}}})
	expect(t, "stored on /v1/in", stored.status, http.StatusOK)
	expectJSON(t, "accepted on /v1/in", parse[object](t, stored.body), `{"accepted":1,"dropped":0,"duplicate":0}`)

	legacy := s.send(s.phones, "/v1/events", object{
		"events": []object{{"id": "in-2", "name": "app_opened", "install": "i1"}},
	})
	expect(t, "stored on legacy /v1/events", legacy.status, http.StatusOK)
	expectJSON(t, "accepted on legacy /v1/events",
		parse[object](t, legacy.body), `{"accepted":1,"dropped":0,"duplicate":0}`)

	refused := s.send(credentials{ID: s.phones.ID, Secret: "wrong"}, "/v1/in", object{"events": []object{}})
	expect(t, "refused", refused.status, http.StatusUnauthorized)
	expect(t, "the page reads why", refused.header.Get("Access-Control-Allow-Origin"), "*")
}

// A page that is closing sends with sendBeacon or fetch's keepalive, which carry
// no Authorization and must need no preflight: a public client's key rides in
// the URL, and its body is plain text.
func TestPageSendsAsItCloses(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	beacon := http.Header{"Content-Type": {"text/plain;charset=UTF-8"}, "Origin": {"https://shop.test"}}
	key := func(from credentials) string { return "/v1/in?key=" + url.QueryEscape(from.ID+":"+from.Secret) }

	sent := s.do(nil, http.MethodPost, key(s.phones), beacon,
		object{"events": []object{{"id": "beacon-1", "name": "app_opened", "install": "i1"}}})
	expect(t, "stored from a closing page", sent.status, http.StatusOK)
	expect(t, "the page reads it", sent.header.Get("Access-Control-Allow-Origin"), "*")
	expectJSON(t, "accepted from a closing page", parse[object](t, sent.body), `{"accepted":1,"dropped":0,"duplicate":0}`)

	wrong := s.do(nil, http.MethodPost, key(credentials{ID: s.phones.ID, Secret: "wrong"}), beacon,
		object{"events": []object{{"id": "beacon-2", "name": "app_opened", "install": "i1"}}})
	expect(t, "a wrong key", wrong.status, http.StatusUnauthorized)

	server := s.do(nil, http.MethodPost, key(s.backend), beacon,
		object{"events": []object{{"id": "beacon-3", "name": "signed_up", "account": "a1"}}})
	expect(t, "a server client's secret in a URL", server.status, http.StatusUnauthorized)
}

// Automated app-store test runs from Apple's 139.178.128.0/17 farm are dropped
// for public clients so shipping builds does not inflate DAU or funnels, while
// other IPs (including 17/8 corporate Wi-Fi) and server clients are unaffected.
func TestReviewerAddressesDropped(t *testing.T) {
	t.Parallel()
	s := newShop(t)

	sendFrom := func(from credentials, path, ip string, body any) answer {
		t.Helper()
		header := http.Header{"X-Forwarded-For": {ip}}
		basic := &http.Request{Header: header}
		basic.SetBasicAuth(from.ID, from.Secret)
		return s.do(nil, http.MethodPost, path, header, body)
	}

	for _, ip := range []string{"139.178.129.25", "139.178.131.78", "::ffff:139.178.130.73"} {
		got := sendFrom(s.phones, "/v1/in", ip, object{
			"events": []object{{"id": "rev-" + ip, "name": "app_opened", "install": "rev-" + ip}},
		})
		expect(t, ip+" events", got.status, http.StatusOK)
		expectJSON(t, ip+" dropped", parse[object](t, got.body), `{"accepted":0,"dropped":1,"duplicate":0}`)

		here := sendFrom(s.phones, "/v1/here", ip, object{"install": "rev-" + ip})
		expect(t, ip+" online", here.status, http.StatusNoContent)
	}

	// Validation still runs before dropping, so malformed payloads still get 400.
	bad := sendFrom(s.phones, "/v1/in", "139.178.129.25", object{
		"events": []object{{"id": "bad-1", "name": "not_allowed", "install": "rev"}},
	})
	expect(t, "malformed reviewer event", bad.status, http.StatusBadRequest)

	// Consumer IPs, 17/8 corporate Wi-Fi, and server clients are accepted normally.
	for _, ip := range []string{"203.0.113.10", "17.58.1.2"} {
		got := sendFrom(s.phones, "/v1/in", ip, object{
			"events": []object{{"id": "ok-" + ip, "name": "app_opened", "install": "ok-" + ip}},
		})
		expect(t, ip+" event", got.status, http.StatusOK)
		expectJSON(t, ip+" accepted", parse[object](t, got.body), `{"accepted":1,"dropped":0,"duplicate":0}`)
		here := sendFrom(s.phones, "/v1/here", ip, object{"install": "ok-" + ip})
		expect(t, ip+" online", here.status, http.StatusNoContent)
	}

	serverEvent := sendFrom(s.backend, "/v1/in", "139.178.129.25", object{
		"events": []object{{"id": "srv-1", "name": "signed_up", "account": "acct-1"}},
	})
	expect(t, "server client unaffected", serverEvent.status, http.StatusOK)
	expectJSON(t, "server client accepted", parse[object](t, serverEvent.body), `{"accepted":1,"dropped":0,"duplicate":0}`)

	expect(t, "only non-reviewer installs online", read[online](s.owner, "/api/online").People, 2)
	recent := read[[]object](s.owner, "/api/recent")
	expect(t, "only non-reviewer + server events stored", len(recent), 3)
}
