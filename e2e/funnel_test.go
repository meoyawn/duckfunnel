package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"syscall"
	"testing"
	"time"
)

const config = `{
  "visitEvents": ["page_viewed"],
  "activeEvents": ["played"],
  "funnels": [{"id": "main", "name": "Visit to paid", "steps": [
    {"label": "Visited", "events": ["page_viewed"]},
    {"label": "Opened", "events": ["app_opened"], "sources": ["app"]},
    {"label": "Signed up", "events": ["signed_up"]},
    {"label": "Paid", "events": ["paid"]}
  ]}]
}`

type funnel struct {
	AnyOrder bool
	Steps    []struct {
		Label         string
		People        int
		Everyone      int
		MedianSeconds *float64
	}
}

type attribution struct {
	Rows []struct {
		Origin  string
		People  []int
		Revenue []struct {
			Currency string
			Amount   int
		}
	}
}

// linked is the same report with the links behind each origin, in the server's own words.
type linked struct {
	Rows []struct {
		Origin string            `json:"origin"`
		Links  []json.RawMessage `json:"links"`
	} `json:"rows"`
}

// shop is a project with the clients a product has, and its owner. Its app's events are dated, so the app is a server
// client here: what a public one sends must be recent, so only "phones" is one.
type shop struct {
	*server

	owner                     *browser
	web, app, phones, backend credentials
}

func newShop(t *testing.T) *shop {
	t.Helper()
	s := newServer(t)
	made := &shop{server: s, owner: s.owner()}
	s.adminWith(config, "config")
	made.web = s.client("web", "server")
	made.app = s.client("app", "server")
	made.phones = s.client("phones", "public", "app_opened", "played")
	made.backend = s.client("backend", "server")
	return made
}

func visit(visitor, at, page, referrer string) object {
	return object{"name": "page_viewed", "visitor": visitor, "time": at, "url": page, "referrer": referrer}
}

func (s *shop) funnel(query string) []int {
	s.t.Helper()
	var people []int
	for _, step := range read[funnel](s.owner, "/api/funnel?"+query).Steps {
		people = append(people, step.People)
	}
	return people
}

const november = "from=2026-11-01&to=2026-11-30"

// One person visits, installs, signs up and pays, on three clients that do not know each other.
func TestPersonIsOneAcrossClients(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.web,
		visit("visitor-1", "2026-11-01T10:00:00Z",
			"https://shop.test/?utm_source=newsletter&utm_medium=email&utm_campaign=launch", ""),
		visit("visitor-1", "2026-11-03T10:00:00Z", "https://shop.test/pricing", "https://www.google.com/"),
		visit("visitor-2", "2026-11-02T10:00:00Z", "https://shop.test/", "https://news.ycombinator.com/item?id=1"),
	)
	s.events(s.app,
		object{"name": "app_opened", "install": "install-1", "os": "ios", "time": "2026-11-04T10:00:00Z"},
		object{"name": "app_opened", "install": "install-9", "time": "2026-11-04T11:00:00Z"},
	)
	expectJSON(t, "before anyone signs in, nothing joins the visit to the install", s.funnel(november), "[2,0,0,0]")

	s.events(s.backend,
		// The sign-in page is where the cookie and the install are seen together.
		object{
			"name": "signed_up", "visitor": "visitor-1", "install": "install-1", "account": "a1",
			"email": "Ann@Example.com", "time": "2026-11-05T10:00:00Z",
		},
		// The payment only knows the email.
		object{
			"id": "in_1", "name": "paid", "email": "ann@example.com ", "amount": 900, "currency": "usd",
			"time": "2026-11-06T10:00:00Z",
		},
	)
	expectJSON(t, "the whole funnel", s.funnel(november), "[2,1,1,1]")

	steps := read[funnel](s.owner, "/api/funnel?"+november).Steps
	expect(t, "everyone who opened the app, joined or not", steps[1].Everyone, 2)

	rows := read[attribution](s.owner, "/api/attribution?by=channel&"+november).Rows
	expectJSON(t, "the first visit gets the credit", rows,
		`[{"Origin":"email","People":[1,1,1,1],"Revenue":[{"Currency":"usd","Amount":900}]},`+
			`{"Origin":"social","People":[1,0,0,0],"Revenue":[]}]`)

	rows = read[attribution](s.owner, "/api/attribution?by=os&"+november).Rows
	expectJSON(t, "by the system they have the app on, who paid first", rows,
		`[{"Origin":"ios","People":[1,1,1,1],"Revenue":[{"Currency":"usd","Amount":900}]},`+
			`{"Origin":"","People":[1,0,0,0],"Revenue":[]}]`)

	again := s.send(s.backend, "/v1/in", object{"events": []object{{
		"id": "in_1", "name": "paid", "email": "ann@example.com", "amount": 900, "currency": "usd",
	}}})
	expect(t, "a repeated payment", string(again.body), `{"accepted":0,"dropped":0,"duplicate":1}`+"\n")
}

// Steps count in order.
func TestFunnelKeepsOrder(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	for i, times := range [][4]string{
		{"2026-11-01", "2026-11-02", "2026-11-03", "2026-11-04"},
		// Signed up before opening the app.
		{"2026-11-03", "2026-11-05", "2026-11-04", "2026-11-06"},
		// Never opened the app.
		{"2026-11-01", "2026-11-02", "2026-11-03", "2026-12-15"},
		// Entered after the range.
		{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"},
	} {
		account := fmt.Sprintf("a%d", i)
		now := "T10:00:00Z"
		if times[3] > "2026-11-30" {
			// The server refuses the future, so the past stands in for it.
			for j := range times {
				times[j] = "2025" + times[j][4:]
			}
		}
		s.events(s.backend,
			object{"name": "page_viewed", "account": account, "time": times[0] + now},
			object{"name": "signed_up", "account": account, "time": times[2] + now},
			object{"name": "paid", "account": account, "time": times[3] + now},
		)
		s.events(s.backend,
			object{"name": "page_viewed", "account": account, "install": "i-" + account, "time": times[0] + now})
		if times[0] > "2026" {
			s.events(s.app, object{"name": "app_opened", "install": "i-" + account, "time": times[1] + now})
		}
	}
	expectJSON(t, "in order", s.funnel("from=2026-11-01&to=2026-11-30"), "[2,2,1,1]")
	expectJSON(t, "the year before", s.funnel("from=2025-11-01&to=2025-11-30"), "[1,0,0,0]")
}

// In any order, a step counts whoever took it and every step before it, after the first, such as people who pay
// before they make anything. How long it usually takes counts only those who took it after the others. No step has a
// deadline: a config from when funnels had one still names it, and it counts for nothing.
func TestFunnelInAnyOrder(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const steps = `"windowDays": 7, "steps": [
	    {"label": "Visited", "events": ["page_viewed"]},
	    {"label": "Signed up", "events": ["signed_up"]},
	    {"label": "Made a project", "events": ["project_created"]},
	    {"label": "Paid", "events": ["paid"]}
	  ]`
	s.adminWith(`{"visitEvents": ["page_viewed"], "activeEvents": ["played"], "funnels": [
	  {"id": "main", "name": "Visit to paid", "anyOrder": true, `+steps+`},
	  {"id": "ordered", "name": "Visit to paid in order", `+steps+`}
	]}`, "config")
	for i, each := range []struct{ signedUp, made, paid string }{
		{"2026-11-01T10:05:00Z", "2026-11-02T10:05:00Z", "2026-11-03T12:05:00Z"},
		// Paid before making a project.
		{"2026-11-01T10:05:00Z", "2026-11-04T10:05:00Z", "2026-11-02T10:05:00Z"},
		// Never made a project.
		{"2026-11-01T10:05:00Z", "", "2026-11-02T10:05:00Z"},
		// Paid 19 days after the visit.
		{"2026-11-01T10:05:00Z", "2026-11-02T10:05:00Z", "2026-11-20T10:05:00Z"},
		// Signed up before the first step.
		{"2026-10-25T10:05:00Z", "2026-11-02T10:05:00Z", "2026-11-03T10:05:00Z"},
		// Made a project before signing up, then paid two hours after signing up.
		{"2026-11-01T10:05:00Z", "2026-11-01T10:01:00Z", "2026-11-01T12:05:00Z"},
	} {
		visitor, account := fmt.Sprintf("v%d", i), fmt.Sprintf("a%d", i)
		s.events(s.web, visit(visitor, "2026-11-01T10:00:00Z", "https://shop.test/", ""))
		s.events(s.backend,
			object{"name": "signed_up", "visitor": visitor, "account": account, "time": each.signedUp},
			object{"name": "paid", "account": account, "amount": 900, "currency": "usd", "time": each.paid},
		)
		if each.made != "" {
			s.events(s.backend, object{"name": "project_created", "account": account, "time": each.made})
		}
	}
	expectJSON(t, "in order, as before", s.funnel("funnel=ordered&"+november), "[6,5,3,2]")

	report := read[funnel](s.owner, "/api/funnel?"+november)
	expect(t, "the report says so", report.AnyOrder, true)
	var people []int
	var medians []*float64
	for _, step := range report.Steps {
		people = append(people, step.People)
		medians = append(medians, step.MedianSeconds)
	}
	expectJSON(t, "in any order", people, "[6,5,4,4]")
	// Paid 26 hours after making a project, 2 after signing up, which came after the project, and 18 days after
	// making one; whoever paid before making a project took no time to get there.
	expectJSON(t, "from the last of the steps before, among those who took the step after them", medians,
		"[null,300,86400,93600]")

	var came []string
	for _, row := range read[attribution](s.owner, "/api/attribution?by=channel&"+november).Rows {
		came = append(came, fmt.Sprint(row.Origin, row.People))
	}
	// Whoever signed up before their first visit came some way nobody saw.
	expectJSON(t, "where they came from, adding up to the funnel", came, `["direct[5 5 4 4]","[1 0 0 0]"]`)
}

// An event that is in two steps takes no time between them, so it says nothing about how long the step usually takes.
func TestUsuallyTakesSkipsAnEventInTwoSteps(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.adminWith(`{"visitEvents": ["page_viewed"], "activeEvents": ["played"], "funnels": [{"id": "main",
	  "name": "First visit to paid", "steps": [
	    {"label": "Came", "events": ["page_viewed", "app_opened", "signed_up"]},
	    {"label": "Got the app", "events": ["download_started", "app_opened", "signed_up"]},
	    {"label": "Signed up", "events": ["signed_up"]}
	  ]}]}`, "config")
	s.events(s.web,
		visit("visitor-1", "2026-11-02T10:00:00Z", "https://shop.test/", ""),
		object{"name": "download_started", "visitor": "visitor-1", "time": "2026-11-02T12:00:00Z"},
		visit("visitor-2", "2026-11-02T10:00:00Z", "https://shop.test/", ""),
		object{"name": "download_started", "visitor": "visitor-2", "time": "2026-11-02T14:00:00Z"},
	)
	// Opening the app is both coming and getting the app.
	s.events(s.app,
		object{"name": "app_opened", "install": "install-1", "time": "2026-11-02T10:00:00Z"},
		object{"name": "app_opened", "install": "install-2", "time": "2026-11-02T11:00:00Z"},
		object{"name": "app_opened", "install": "install-3", "time": "2026-11-02T12:00:00Z"},
	)
	s.events(s.backend,
		object{"name": "signed_up", "account": "a1", "install": "install-1", "time": "2026-11-03T10:00:00Z"},
		// Signing up is all three steps at once.
		object{"name": "signed_up", "account": "a2", "time": "2026-11-03T10:00:00Z"},
	)
	steps := read[funnel](s.owner, "/api/funnel?"+november).Steps
	var people []int
	var medians []*float64
	for _, step := range steps {
		people = append(people, step.People)
		medians = append(medians, step.MedianSeconds)
	}
	expectJSON(t, "everyone still counts", people, "[6,6,2]")
	expectJSON(t, "from the visit to the download, then from opening the app to signing up", medians,
		"[null,10800,86400]")
}

// Two accounts on one phone stay two people, and the phone follows the last one.
func TestSharedPhoneIsTwoPeople(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend,
		object{"name": "signed_up", "account": "a1", "install": "phone", "time": "2026-11-01T10:00:00Z"},
		object{"name": "signed_up", "account": "a2", "install": "phone", "time": "2026-11-02T10:00:00Z"},
	)
	s.events(s.app, object{"name": "played", "install": "phone", "time": "2026-11-03T10:00:00Z"})
	steps := read[funnel](s.owner, "/api/funnel?"+november).Steps
	expect(t, "people who signed up", steps[2].Everyone, 2)

	first := s.person("a1")
	second := s.person("a2")
	expect(t, "what the first one did", len(first.Events), 1)
	expect(t, "what the second one did, with the phone", len(second.Events), 2)
}

type person struct {
	ID     string
	Events []struct{ Name string }
}

func (s *shop) person(query string) person {
	s.t.Helper()
	got := s.owner.post("/api/people/find", object{"query": query})
	if got.status != http.StatusOK {
		s.t.Fatalf("find %q: %d %s", query, got.status, got.body)
	}
	found := parse[struct{ Person string }](s.t, got.body)
	return read[person](s.owner, "/api/people/"+found.Person)
}

// The most telling sign of where a visit came from wins.
func TestChannels(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	for i, each := range []struct{ page, referrer, channel string }{
		{"https://shop.test/", "", "direct"},
		{"https://shop.test/", "https://www.google.com/", "search"},
		{"https://shop.test/", "https://www.google.co.uk/", "search"},
		{"https://shop.test/?gclid=1", "https://www.google.com/", "paid search"},
		{"https://shop.test/?utm_source=facebook&utm_medium=cpc", "", "paid social"},
		{"https://shop.test/", "https://m.youtube.com/watch?v=1", "video"},
		{"https://shop.test/", "https://chatgpt.com/", "ai"},
		{"https://shop.test/", "https://gemini.google.com/app", "ai"},
		{"https://shop.test/", "https://mail.google.com/", "email"},
		{"https://shop.test/", "android-app://com.google.android.gm/", "email"},
		{"https://shop.test/?utm_source=partner", "", "campaign"},
		{"https://shop.test/", "https://blog.example.org/post", "referral"},
	} {
		s.events(s.web, visit(fmt.Sprintf("v%d", i), "2026-11-01T10:00:00Z", each.page, each.referrer))
	}
	// Coming back from Google's sign-in, or from another page of the site, is not where anyone came from: whoever
	// came that way first is not known.
	s.events(s.web,
		visit("signed-in", "2026-11-01T10:00:00Z", "https://shop.test/", "https://accounts.google.com/"),
		visit("inside", "2026-11-01T10:00:00Z", "https://shop.test/pricing", "https://www.shop.test/"),
	)
	got := map[string]int{}
	for _, row := range read[attribution](s.owner, "/api/attribution?by=channel&"+november).Rows {
		got[row.Origin] = row.People[0]
	}
	expectJSON(t, "channels", got, `{"":2,"ai":2,"campaign":1,"direct":1,"email":2,"paid search":1,"paid social":1,`+
		`"referral":1,"search":2,"video":1}`)
}

// Behind each origin are the links people came by, with how far they got and what they paid.
func TestAttributionLinks(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const letter = "https://shop.test/?utm_source=news&utm_medium=email&utm_campaign=launch&utm_content="
	for i, each := range []struct{ page, referrer string }{
		{"https://shop.test/", "https://blog.example.org/post"},
		{"https://shop.test/", "https://blog.example.org/another"},
		{"https://shop.test/", "https://github.com/"},
		// One email, whichever mail app it was opened in, and another one.
		{letter + "a", ""},
		{letter + "a", "https://mail.google.com/"},
		{letter + "b", ""},
		// A labeled link still says which site it was on.
		{"https://shop.test/?utm_source=maker", "https://news.ycombinator.com/"},
		{"https://shop.test/", ""},
	} {
		s.events(s.web, visit(fmt.Sprintf("v%d", i), "2026-11-01T10:00:00Z", each.page, each.referrer))
	}
	s.events(s.backend,
		object{"name": "signed_up", "visitor": "v2", "account": "a2", "time": "2026-11-02T10:00:00Z"},
		object{"name": "paid", "account": "a2", "amount": 900, "currency": "usd", "time": "2026-11-03T10:00:00Z"},
		object{"name": "paid", "account": "a2", "amount": 100, "currency": "eur", "time": "2026-11-04T10:00:00Z"},
	)
	expectJSON(t, "by channel", s.links("channel"), `{`+
		`"direct":[{"channel":"direct","people":[1,0,0,0],"paying":0,"revenue":[]}],`+
		`"email":[`+
		`{"channel":"email","source":"news","medium":"email","campaign":"launch","content":"a",`+
		`"people":[2,0,0,0],"paying":0,"revenue":[]},`+
		`{"channel":"email","source":"news","medium":"email","campaign":"launch","content":"b",`+
		`"people":[1,0,0,0],"paying":0,"revenue":[]}],`+
		`"referral":[`+
		`{"channel":"referral","referrer":"blog.example.org","people":[2,0,0,0],"paying":0,"revenue":[]},`+
		`{"channel":"referral","referrer":"github.com","people":[1,0,0,0],"paying":1,`+
		`"revenue":[{"currency":"usd","amount":900},{"currency":"eur","amount":100}]}],`+
		`"social":[{"channel":"social","referrer":"news.ycombinator.com","source":"maker",`+
		`"people":[1,0,0,0],"paying":0,"revenue":[]}]}`)
	expectJSON(t, "by campaign", len(s.links("campaign")["launch"]), "2")

	// Only the links that brought the most are sent.
	for i := range 60 {
		s.events(s.web, visit(fmt.Sprintf("w%d", i), "2026-11-01T10:00:00Z", "https://shop.test/",
			fmt.Sprintf("https://site-%d.example/", i)))
	}
	links := s.links("channel")["referral"]
	expect(t, "how many links", len(links), 50)
	expectJSON(t, "the first of them", links[0],
		`{"channel":"referral","referrer":"blog.example.org","people":[2,0,0,0],"paying":0,"revenue":[]}`)
}

func (s *shop) links(by string) map[string][]json.RawMessage {
	s.t.Helper()
	found := map[string][]json.RawMessage{}
	for _, row := range read[linked](s.owner, "/api/attribution?sort=people&by="+by+"&"+november).Rows {
		found[row.Origin] = row.Links
	}
	return found
}

// A person on two devices is one active person, in every window.
func TestActivePeopleCountOnce(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend,
		object{"name": "signed_in", "account": "a1", "install": "i1", "visitor": "v1", "time": "2026-10-01T10:00:00Z"})
	s.events(s.app,
		object{"name": "played", "install": "i1", "os": "ios", "time": "2026-11-10T10:00:00Z"},
		object{"name": "played", "install": "i2", "os": "macos", "time": "2026-11-10T11:00:00Z"},
		object{"name": "played", "install": "i2", "os": "macos", "time": "2026-11-14T11:00:00Z"},
		// Opening the app is not using it.
		object{"name": "app_opened", "install": "i3", "time": "2026-11-10T11:00:00Z"},
	)
	s.events(s.web, object{"name": "played", "visitor": "v1", "time": "2026-11-10T12:00:00Z"})

	days := map[string]string{}
	for _, each := range s.active("from=2026-11-09&to=2026-11-30").Parts[0].Days {
		days[each.Day] = fmt.Sprint(each.DAU, each.WAU, each.MAU)
	}
	expectJSON(t, "days", []string{
		days["2026-11-09"], days["2026-11-10"], days["2026-11-11"], days["2026-11-14"], days["2026-11-16"],
		days["2026-11-17"], days["2026-11-20"], days["2026-11-21"], days["2026-11-30"],
	}, `["0 0 0","2 2 2","0 2 2","1 2 2","0 2 2","0 1 2","0 1 2","0 0 2","0 0 2"]`)

	surfaces := s.active("from=2026-11-10&to=2026-11-10").Surfaces
	expectJSON(t, "surfaces overlap", surfaces, `[`+
		`{"Source":"app","DAU":2,"Systems":[{"OS":"ios","DAU":1},{"OS":"macos","DAU":1}],"Several":{"DAU":0}},`+
		`{"Source":"web","DAU":1,"Systems":[{"OS":"","DAU":1}],"Several":{"DAU":0}}]`)

	mac := s.active("from=2026-11-14&to=2026-11-14&source=app&os=macos")
	expectJSON(t, "one system of the app", mac.Parts,
		`[{"Part":"","Days":[{"Day":"2026-11-14","DAU":1,"WAU":1,"MAU":1}]}]`)
	expect(t, "nobody's system", len(s.active("from=2026-11-14&to=2026-11-14&os=linux").Parts[0].Days), 1)
}

// Someone with a phone and a computer is one person in the totals, and is on both systems.
func TestActivePersonOnTwoSystems(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.app,
		object{"name": "played", "install": "phone", "os": "ios", "time": "2026-11-10T10:00:00Z"},
		object{"name": "played", "install": "computer", "os": "windows", "time": "2026-11-10T11:00:00Z"},
		object{"name": "played", "install": "other", "os": "ios", "time": "2026-11-10T11:00:00Z"},
	)
	expect(t, "before they sign in, there are three", s.active(november).Parts[0].Days[9].DAU, 3)

	s.events(s.backend,
		object{"name": "signed_in", "account": "a1", "install": "phone", "time": "2026-11-11T10:00:00Z"},
		object{"name": "signed_in", "account": "a1", "install": "computer", "time": "2026-11-11T10:00:00Z"})
	got := s.active("from=2026-11-10&to=2026-11-10&split=os")
	expectJSON(t, "each system counts them", got.Parts, `[`+
		`{"Part":"ios","Days":[{"Day":"2026-11-10","DAU":2,"WAU":2,"MAU":2}]},`+
		`{"Part":"windows","Days":[{"Day":"2026-11-10","DAU":1,"WAU":1,"MAU":1}]}]`)
	expect(t, "the total counts them once", got.Everyone.DAU, 2)
	expect(t, "how many that is", got.Surfaces[0].Several.DAU, 1)

	wrong := s.owner.get("/api/active?split=person")
	expect(t, "a split there is not", wrong.status, http.StatusBadRequest)
}

type active struct {
	Parts []struct {
		Part string
		Days []struct {
			Day           string
			DAU, WAU, MAU int
		}
	}
	Everyone struct{ DAU int }
	Surfaces []struct {
		Source  string
		DAU     int
		Systems []struct {
			OS  string
			DAU int
		}
		Several struct{ DAU int }
	}
}

func (s *shop) active(query string) active {
	s.t.Helper()
	return read[active](s.owner, "/api/active?"+query)
}

// Someone belongs to the week they were first active in, whatever they did before that.
func TestRetention(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const day = 24 * time.Hour
	now := time.Now().UTC().Truncate(day)
	monday := now.Add(-time.Duration((int(now.Weekday())+6)%7) * day).Add(-21 * day)
	at := func(days int) string { return monday.AddDate(0, 0, days).Add(10 * time.Hour).Format(time.RFC3339) }
	s.events(s.app,
		object{"name": "app_opened", "install": "i1", "time": at(-7)},
		object{"name": "played", "install": "i1", "time": at(1)},
		object{"name": "played", "install": "i1", "time": at(2)},
		object{"name": "played", "install": "i1", "time": at(15)},
		object{"name": "played", "install": "i2", "time": at(6)},
		object{"name": "played", "install": "i3", "time": at(8)},
	)
	type cohort struct {
		Week   string
		People int
		Weeks  []int
	}
	cohorts := read[[]cohort](s.owner, "/api/retention?weeks=12")
	expect(t, "cohorts", fmt.Sprint(cohorts), fmt.Sprintf("[{%s 2 [2 0 1 0]} {%s 1 [1 0 0]}]",
		monday.Format(time.DateOnly), monday.Add(7*day).Format(time.DateOnly)))
}

// What an installed app can send is what anyone can send.
func TestPublicClientIsNotTrusted(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	for what, event := range map[string]object{
		"an event that is not allowed": {"id": "1", "name": "paid", "install": "i1"},
		"an account":                   {"id": "1", "name": "played", "install": "i1", "account": "a1"},
		"an email":                     {"id": "1", "name": "played", "install": "i1", "email": "ann@example.com"},
		"a visitor":                    {"id": "1", "name": "played", "install": "i1", "visitor": "v1"},
		"money":                        {"id": "1", "name": "played", "install": "i1", "amount": 1, "currency": "usd"},
		"nobody":                       {"id": "1", "name": "played"},
		"a list":                       {"id": "1", "name": "played", "install": "i1", "properties": object{"a": []int{1}}},
	} {
		got := s.send(s.phones, "/v1/in", object{"events": []object{event}})
		expect(t, what, got.status, http.StatusBadRequest)
	}
	got := s.send(s.phones, "/v1/forget", object{"account": "a1"})
	expect(t, "forgetting an account", got.status, http.StatusBadRequest)
	got = s.send(credentials{s.phones.ID, s.web.Secret}, "/v1/in", object{"events": []object{}})
	expect(t, "another client's secret", got.status, http.StatusUnauthorized)

	late := object{"id": "late", "name": "played", "install": "i1", "time": "2999-01-01T00:00:00Z"}
	got = s.send(s.phones, "/v1/in", object{"events": []object{late}})
	expect(t, "a phone with a wrong clock", string(got.body), `{"accepted":0,"dropped":1,"duplicate":0}`+"\n")
	crawler := visit("v1", "2026-11-01T10:00:00Z", "https://shop.test/", "")
	crawler["id"], crawler["user_agent"] = "crawler", "Mozilla/5.0 (compatible; Googlebot/2.1)"
	got = s.send(s.web, "/v1/in", object{"events": []object{crawler}})
	expect(t, "a crawler", string(got.body), `{"accepted":0,"dropped":1,"duplicate":0}`+"\n")

	var last answer
	for range 100 {
		last = s.send(s.phones, "/v1/in", object{"events": []object{}})
	}
	expect(t, "a flood", last.status, http.StatusTooManyRequests)
}

func TestForget(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.web, visit("v1", "2026-11-01T10:00:00Z", "https://shop.test/", ""))
	s.events(s.phones, object{"name": "app_opened", "install": "i1"})
	s.events(s.backend,
		object{
			"name": "signed_up", "visitor": "v1", "install": "i1", "account": "a1", "email": "ann@example.com",
			"time": "2026-11-03T10:00:00Z",
		},
		object{"name": "signed_up", "account": "a2", "time": "2026-11-03T10:00:00Z"},
	)

	got := s.send(s.phones, "/v1/forget", object{"install": "i1"})
	expect(t, "an app turned off", got.status, http.StatusNoContent)
	expectJSON(t, "its own events are gone, the visit and the sign-up are not", s.person("a1").Events,
		`[{"Name":"signed_up"},{"Name":"page_viewed"}]`)

	got = s.send(s.backend, "/v1/forget", object{"account": "a1"})
	expect(t, "a deleted account", got.status, http.StatusNoContent)
	for _, query := range []string{"a1", "ann@example.com", "v1", "i1"} {
		got := s.owner.post("/api/people/find", object{"query": query})
		expect(t, "finding "+query, got.status, http.StatusNotFound)
	}
	steps := read[funnel](s.owner, "/api/funnel?"+november).Steps
	expect(t, "who signed up", steps[2].Everyone, 1)
	expect(t, "who visited", steps[0].Everyone, 0)
}

// How someone came is what their visits say, so it goes with the visits they take back, and what they did with an
// account stays.
func TestForgetVisits(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	site := s.client("site", "public", "page_viewed")
	now := time.Now().UTC()
	ago := func(hours int) string { return now.Add(-time.Duration(hours) * time.Hour).Format(time.RFC3339) }
	browsers := []string{"laptop", "desktop", "phone"}
	for i, browser := range browsers {
		s.events(site, object{
			"name": "page_viewed", "install": browser, "country": []string{"DE", "FR", "IT"}[i], "time": ago(9 - i),
			"url":      "https://shop.test/" + browser + "?utm_campaign=launch&utm_source=" + browser,
			"referrer": "https://blog.example.org/",
		})
	}
	for i, browser := range browsers {
		s.events(s.backend, object{"name": "signed_in", "account": "a1", "install": browser, "time": ago(5 - i)})
	}

	type origin struct {
		FirstSeen                                             string
		Channel, Source, Campaign, Referrer, Landing, Country *string
	}
	came := func() string {
		one := read[origin](s.owner, "/api/people/"+s.person("a1").ID)
		text, err := json.Marshal(one)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	by := func(browser, country string, hours int) string {
		return fmt.Sprintf(`{"FirstSeen":%q,"Channel":"referral","Source":%q,"Campaign":"launch",`+
			`"Referrer":"blog.example.org","Landing":"/%s","Country":%q}`, ago(hours), browser, browser, country)
	}
	expect(t, "with every visit", came(), by("laptop", "DE", 9))
	for _, step := range []struct{ forgotten, what, want string }{
		{"desktop", "without a later visit", by("laptop", "DE", 9)},
		{"laptop", "without the first visit", by("phone", "IT", 7)},
		{"phone", "without any visit", fmt.Sprintf(`{"FirstSeen":%q,"Channel":null,"Source":null,"Campaign":null,`+
			`"Referrer":null,"Landing":null,"Country":null}`, ago(5))},
	} {
		got := s.send(site, "/v1/forget", object{"install": step.forgotten})
		expect(t, "forgetting the "+step.forgotten, got.status, http.StatusNoContent)
		expect(t, step.what, came(), step.want)
	}
	expectJSON(t, "what they did with an account", s.person("a1").Events,
		`[{"Name":"signed_in"},{"Name":"signed_in"},{"Name":"signed_in"}]`)
}

// The team's own activity can be taken out of the reports.
func TestHiddenPeople(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend, object{"name": "signed_up", "account": "a1", "time": "2026-11-03T10:00:00Z"})
	one := s.person("a1")
	got := s.owner.post("/api/people/"+one.ID+"/hide", object{"hidden": true})
	expect(t, "hide", got.status, http.StatusOK)
	steps := read[funnel](s.owner, "/api/funnel?"+november).Steps
	expect(t, "who signed up", steps[2].Everyone, 0)
	expect(t, "their own page", len(s.person("a1").Events), 1)
}

// The project's own addresses keep their people out of the reports from the moment they sign up, with every browser
// they turn out to have used, while a customer at the same shop's domain stays in.
func TestHiddenEmails(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	settings := parse[object](t, []byte(config))
	settings["hiddenEmails"] = []string{"nope"}
	got := s.owner.do(s.owner.jar, http.MethodPut, "/api/config", nil, settings)
	expect(t, "a rule that is no address", got.status, http.StatusBadRequest)
	settings["hiddenEmails"] = []string{"boss@shop.test", "@team.test"}
	got = s.owner.do(s.owner.jar, http.MethodPut, "/api/config", nil, settings)
	expect(t, "the team's addresses", got.status, http.StatusOK)

	s.events(s.web,
		visit("v-ann", "2026-11-02T10:00:00Z", "https://shop.test/", ""),
		visit("v-boss", "2026-11-02T10:00:00Z", "https://shop.test/", ""),
		visit("v-cat", "2026-11-02T10:00:00Z", "https://shop.test/", ""),
		visit("v-ann-phone", "2026-11-04T10:00:00Z", "https://shop.test/", ""),
	)
	s.events(s.backend,
		object{
			"name": "signed_up", "visitor": "v-ann", "account": "ann", "email": " Ann@Team.TEST ",
			"time": "2026-11-02T10:05:00Z",
		},
		object{
			"name": "signed_up", "visitor": "v-boss", "account": "boss", "email": "boss@shop.test",
			"time": "2026-11-02T10:05:00Z",
		},
		object{
			"name": "signed_up", "visitor": "v-cat", "account": "cat", "email": "cat@shop.test",
			"time": "2026-11-02T10:05:00Z",
		},
		object{"name": "paid", "account": "ann", "amount": 1900, "currency": "usd", "time": "2026-11-03T10:00:00Z"},
		// Ann signs in on a phone whose visit counted before anyone knew it was hers.
		object{"name": "signed_in", "account": "ann", "visitor": "v-ann-phone", "time": "2026-11-04T10:05:00Z"},
		object{"name": "signed_up", "account": "dee", "time": "2026-11-05T10:00:00Z"},
	)
	// A browser hidden by hand keeps its person hidden when it signs in to an account.
	s.events(s.web, visit("v-dee", "2026-11-06T10:00:00Z", "https://shop.test/", ""))
	got = s.owner.post("/api/people/"+s.person("v-dee").ID+"/hide", object{"hidden": true})
	expect(t, "hide a browser", got.status, http.StatusOK)
	s.events(s.backend, object{"name": "signed_in", "account": "dee", "visitor": "v-dee", "time": "2026-11-06T10:05:00Z"})

	var everyone []int
	for _, step := range read[funnel](s.owner, "/api/funnel?"+november).Steps {
		everyone = append(everyone, step.Everyone)
	}
	expectJSON(t, "only the customer", everyone, "[1,0,1,0]")
}

// An accepted event survives the process being killed.
func TestAcceptedEventsSurviveAKill(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.backend, object{"name": "signed_up", "account": "a1", "time": "2026-11-03T10:00:00Z"})
	s.stop(syscall.SIGKILL)
	s.start()
	expect(t, "events", len(s.person("a1").Events), 1)
	s.events(s.backend, object{"name": "paid", "account": "a1", "amount": 900, "currency": "usd"})
	expect(t, "events after", len(s.person("a1").Events), 2)
}
