package e2e_test

import (
	"net/http"
	"testing"
)

// An app in a browser sends from its own page, on another origin than
// duckfunnel's: browsers ask first, then let the page read the answer.
func TestBrowserApp(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const page = "https://app.shop.test"

	for _, path := range []string{"/v1/events", "/v1/online", "/v1/forget"} {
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
	sent := s.send(s.phones, "/v1/online", object{"install": "i1", "user_agent": mac})
	expect(t, "online from a page", sent.status, http.StatusNoContent)
	expect(t, "the page reads it", sent.header.Get("Access-Control-Allow-Origin"), "*")
	expectJSON(t, "its system", read[online](s.owner, "/api/projects/shop/online").Sources,
		`[{"Source":"phones","People":1,"Systems":[{"OS":"macos","People":1}]}]`)

	refused := s.send(credentials{ID: s.phones.ID, Secret: "wrong"}, "/v1/events", object{"events": []object{}})
	expect(t, "refused", refused.status, http.StatusUnauthorized)
	expect(t, "the page reads why", refused.header.Get("Access-Control-Allow-Origin"), "*")
}
