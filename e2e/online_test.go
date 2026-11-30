package e2e_test

import (
	"net/http"
	"testing"
)

type online struct {
	People  int
	Sources []struct {
		Source  string
		People  int
		Systems []struct {
			OS     string
			People int
		}
	}
	Rows []struct {
		Person *string
		Source string
		Path   string
		OS     string
	}
}

func (s *shop) here(from credentials, who object) {
	s.t.Helper()
	got := s.send(from, "/v1/online", who)
	expect(s.t, "say who is here: "+string(got.body), got.status, http.StatusNoContent)
}

// Someone with the website and the app open is one person, and each surface counts its own.
func TestOnline(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	read := func() online { return read[online](s.owner, "/api/projects/shop/online") }
	expectJSON(t, "nobody yet", read(), `{"People":0,"Sources":[],"Rows":[]}`)

	const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/142.0.0.0 Safari/537.36"
	page := object{"visitor": "v1", "url": "https://shop.test/app?token=secret", "user_agent": mac}
	s.here(s.web, page)
	s.here(s.web, page)
	s.here(s.web, object{"visitor": "v9", "user_agent": "Mozilla/5.0 (compatible; Googlebot/2.1)"})
	s.here(s.phones, object{"install": "i1", "os": "ios"})
	s.here(s.phones, object{"install": "i2", "os": "windows"})
	expectJSON(t, "strangers", read().Sources, `[`+
		`{"Source":"phones","People":2,"Systems":[{"OS":"ios","People":1},{"OS":"windows","People":1}]},`+
		`{"Source":"web","People":1,"Systems":[{"OS":"macos","People":1}]}]`)
	expect(t, "strangers in all", read().People, 3)

	s.events(s.backend, object{"name": "signed_in", "visitor": "v1", "install": "i1", "account": "a1"})
	person := s.person("a1").ID
	got := read()
	expect(t, "the visitor is the listener", got.People, 2)
	last := got.Rows[len(got.Rows)-1]
	expect(t, "who they are", *last.Person, person)
	expect(t, "the page, without its query", last.Path, "/app")
	expect(t, "nobody's event", got.Rows[0].Person == nil, true)

	hidden := s.owner.post("/api/projects/shop/people/"+person+"/hide", object{"hidden": true})
	expect(t, "hide", hidden.status, http.StatusOK)
	expect(t, "without the team", read().People, 1)

	gone := s.send(s.phones, "/v1/forget", object{"install": "i2"})
	expect(t, "an app turned off", gone.status, http.StatusNoContent)
	expect(t, "is not online", read().People, 0)
}

func TestOnlineRefuses(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	for what, who := range map[string]object{
		"nobody":     {},
		"an account": {"install": "i1", "account": "a1"},
		"a visitor":  {"install": "i1", "visitor": "v1"},
		"a system":   {"install": "i1", "os": "beos"},
		"a country":  {"install": "i1", "country": "nowhere"},
	} {
		got := s.send(s.phones, "/v1/online", who)
		expect(t, what, got.status, http.StatusBadRequest)
	}
	stranger := s.browser().get("/api/projects/shop/online")
	expect(t, "someone signed out", stranger.status, http.StatusUnauthorized)
}
