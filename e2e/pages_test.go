package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// store is a project whose funnel goes from a visit through a signup and a checkout to paying, as a shop's does.
type store struct {
	*server

	owner        *browser
	web, backend credentials
}

const storeConfig = `{
  "visitEvents": ["page_viewed"],
  "funnels": [{"id": "main", "name": "Visit to paid", "windowDays": 30, "steps": [
    {"label": "Visited", "events": ["page_viewed"]},
    {"label": "Signed up", "events": ["signed_up"]},
    {"label": "Started checkout", "events": ["checkout_started"]},
    {"label": "Paid", "events": ["paid"]}
  ]}]
}`

func newStore(t *testing.T) *store {
	t.Helper()
	s := newServer(t)
	made := &store{server: s, owner: s.owner()}
	s.adminWith(storeConfig, "config")
	made.web = s.client("web", "server")
	made.backend = s.client("backend", "server")
	return made
}

// buys has someone who visited sign up at a moment, start checking out ten minutes later and pay ten after that.
func (s *store) buys(visitor, at string) {
	s.t.Helper()
	s.signsUp(visitor, at+":00Z")
	s.events(s.backend,
		object{"name": "checkout_started", "account": "a-" + visitor, "time": at + ":10Z"},
		object{"name": "paid", "account": "a-" + visitor, "amount": 1900, "currency": "usd", "time": at + ":20Z"},
	)
}

func (s *store) signsUp(visitor, at string) {
	s.t.Helper()
	s.events(s.backend, object{"name": "signed_up", "visitor": visitor, "account": "a-" + visitor, "time": at})
}

// row says a row as its name, people at the first step, people who paid, and whether its rate ranks with the rest.
type row struct {
	Origin, Path string
	Unknown      bool
	Small        bool
	People       []int
}

func (r row) String() string {
	name := r.Origin + r.Path
	if r.Unknown {
		name = "unknown"
	}
	small := ""
	if r.Small {
		small = " small"
	}
	return fmt.Sprintf("%s %d %d%s", name, r.People[0], r.People[len(r.People)-1], small)
}

type table struct {
	Sort        string
	MinVisitors int
	Rows        []row
}

func (t table) said() []string {
	all := []string{}
	for _, each := range t.Rows {
		all = append(all, each.String())
	}
	return all
}

// Ranked by visit to paid, pages people first came to with too few people for a rate go below the rest, the unknown
// last of all.
func TestRankByRate(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	land := func(page string, visitors ...string) {
		for _, each := range visitors {
			s.events(s.web, visit(each, "2026-11-02T10:00:00Z", "https://shop.test"+page, ""))
		}
	}
	land("/a", "a1", "a2", "a3", "a4")
	land("/b", "b1", "b2", "b3", "b4", "b5")
	land("/c", "c1")
	land("/d", "d1", "d2", "d3")
	for _, each := range []string{"a1", "a2", "b1", "c1"} {
		s.buys(each, "2026-11-03T10:00")
	}
	s.signsUp("d1", "2026-11-03T10:00:00Z")
	// Nobody saw how this one came.
	s.events(s.backend,
		object{"name": "signed_up", "account": "a-u", "time": "2026-11-04T10:00:00Z"},
		object{"name": "paid", "account": "a-u", "amount": 1900, "currency": "usd", "time": "2026-11-04T11:00:00Z"},
	)

	ranked := read[table](s.owner, "/api/attribution?by=landing_page&sort=rate3&min_visitors=3&"+november)
	expect(t, "ranked by visit to paid", ranked.Sort, "rate3")
	expectJSON(t, "the highest rate first, too few people below, the unknown last", ranked.said(),
		`["/a 4 2","/b 5 1","/d 3 0","/c 1 1 small","unknown 0 0 small"]`)

	fewest := read[table](s.owner, "/api/attribution?by=landing_page&sort=rate3&"+november)
	expect(t, "twenty people for a rate unless asked", fewest.MinVisitors, 20)
	expectJSON(t, "all too few, still by rate", fewest.said(),
		`["/c 1 1 small","/a 4 2 small","/b 5 1 small","/d 3 0 small","unknown 0 0 small"]`)

	byRevenue := read[table](s.owner, "/api/attribution?by=landing_page&"+november)
	expectJSON(t, "nothing small unless ranked by a rate", byRevenue.said(),
		`["/a 4 2","/b 5 1","/c 1 1","/d 3 0","unknown 0 0"]`)

	for _, asked := range []string{"sort=rate4", "sort=rate0", "sort=rate01", "min_visitors=-1", "min_visitors=x"} {
		expect(t, asked, s.owner.get("/api/attribution?"+asked+"&"+november).status, http.StatusBadRequest)
	}
}

// A page counts for whoever went on from it, whether or not it was the first they came to, and for nobody who paid
// before viewing it. A model asking through MCP gets the numbers the dashboard shows.
func TestPagesViewedBeforeConverting(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	s.events(s.web,
		visit("p1", "2026-11-02T10:00:00Z", "https://shop.test/blog/x", ""),
		visit("p1", "2026-11-02T10:05:00Z", "https://shop.test/pricing", ""),
		visit("p2", "2026-11-02T11:00:00Z", "https://shop.test/pricing", ""),
		// Nobody who viewed it paid.
		visit("p2", "2026-11-02T11:01:00Z", "https://shop.test/about", ""),
		visit("p3", "2026-11-02T12:00:00Z", "https://shop.test/blog/x", ""),
	)
	s.buys("p1", "2026-11-02T10:10")
	s.signsUp("p2", "2026-11-02T11:10:00Z")
	s.buys("p3", "2026-11-02T12:10")
	// Viewed after paying.
	s.events(s.web, visit("p3", "2026-11-02T13:00:00Z", "https://shop.test/pricing", ""))

	pages := s.owner.get("/api/pages?" + november)
	expect(t, "pages", pages.status, http.StatusOK)
	expectJSON(t, "every page viewed before going on, by what was paid after it",
		parse[struct{ Rows json.RawMessage }](t, pages.body).Rows, `[`+
			`{"path":"/blog/x","people":[2,2,2,2],"paying":2,"revenue":[{"currency":"usd","amount":3800}]},`+
			`{"path":"/pricing","people":[3,2,1,1],"paying":1,"revenue":[{"currency":"usd","amount":1900}]},`+
			`{"path":"/about","people":[1,1,0,0],"paying":0,"revenue":[]}]`)
	landed := s.owner.get("/api/attribution?by=landing_page&sort=people&" + november)
	expectJSON(t, "while by the first page, the pricing page brought one who paid nothing",
		parse[table](t, landed.body).said(), `["/blog/x 2 2","/pricing 1 0"]`)

	_, tokens := s.owner.connect()
	agent := s.agent(tokens.Access)
	for tool, asked := range map[string]struct {
		arguments object
		dashboard answer
	}{
		"pages": {
			object{"from": "2026-11-01", "to": "2026-11-30", "sort": "rate3", "min_visitors": 3},
			s.owner.get("/api/pages?sort=rate3&min_visitors=3&" + november),
		},
		"attribution": {object{"by": "landing_page", "sort": "people", "from": "2026-11-01", "to": "2026-11-30"}, landed},
	} {
		text, failed := call(t, agent, tool, asked.arguments)
		expect(t, tool+" is refused", failed, false)
		expect(t, tool+" through MCP", canonical(t, []byte(text)), canonical(t, asked.dashboard.body))
	}
}

// canonical is JSON written the one way, whatever order its keys came in.
func canonical(t *testing.T, text []byte) string {
	t.Helper()
	again, err := json.Marshal(parse[any](t, text))
	if err != nil {
		t.Fatal(err)
	}
	return string(again)
}
