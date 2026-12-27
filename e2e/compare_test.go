package e2e_test

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type outcome struct {
	People int
	Goals  []struct {
		Goal   string
		People int
		Rate   *float64
	}
	Revenue []struct {
		Currency string
		Amount   int
	}
}

// String is the people, how many reached each goal with the rate if there is one, and the money.
func (o outcome) String() string {
	said := []string{strconv.Itoa(o.People)}
	for _, goal := range o.Goals {
		said = append(said, goal.Goal, strconv.Itoa(goal.People))
		if goal.Rate != nil {
			said = append(said, fmt.Sprintf("%.2f", *goal.Rate))
		}
	}
	for _, money := range o.Revenue {
		said = append(said, strconv.Itoa(money.Amount), money.Currency)
	}
	return strings.Join(said, " ")
}

type comparison struct {
	Days   int
	Ranges []struct {
		From, To             string
		Finished, Unfinished outcome
	}
	Verdicts []struct {
		Goal    string
		Differs bool
		Says    string
	}
}

func days(from, to string) object { return object{"from": from, "to": to} }

func compare(t *testing.T, agent *mcp.ClientSession, arguments object) comparison {
	t.Helper()
	text, failed := call(t, agent, "compare", arguments)
	if failed {
		t.Fatalf("compare: %s", text)
	}
	return parse[comparison](t, []byte(text))
}

func (s *store) agentWithToken() *mcp.ClientSession {
	s.t.Helper()
	return s.agent(parse[struct{ Token string }](s.t, []byte(s.admin("token", "--name", "x"))).Token)
}

// Everything here is set against now, so that some people's window is over and others' is not, whenever it runs.
func TestCompareCountsWhatFollowedTheStart(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	const (
		window = 7 * 24 * time.Hour
		phone  = "phone-1"
	)
	now := time.Now().UTC()
	// The change shipped between the two.
	before, after := now.Add(-30*24*time.Hour), now.Add(-10*24*time.Hour)
	does := func(who, name string, at time.Time) object {
		return object{"name": name, "account": who, "time": at.Format(time.RFC3339Nano)}
	}
	starts := func(who, plan string, at time.Time) object {
		event := does(who, "signed_up", at)
		event["properties"] = object{"plan": plan}
		return event
	}
	pays := func(who string, amount int, at time.Time) object {
		name := "paid"
		if amount < 0 {
			name = "refunded"
		}
		event := does(who, name, at)
		event["amount"], event["currency"] = amount, "usd"
		return event
	}
	s.events(s.backend,
		starts("before-1", "team", before),
		does("before-1", "checkout_started", before.Add(time.Minute)),
		pays("before-1", 1900, before.Add(time.Hour)),
		// The renewal is after the window, so neither the money nor a second payment counts.
		pays("before-1", 1900, before.Add(window+time.Hour)),
		starts("before-2", "team", before),
		pays("before-2", 1900, before.Add(time.Hour)),
		pays("before-2", -1500, before.Add(2*time.Hour)),
		// A window ends as it says: at its last moment, it is over.
		starts("before-3", "team", before),
		does("before-3", "checkout_started", before.Add(window)),
		starts("before-4", "team", before),
		does("before-4", "checkout_started", before.Add(window-time.Second)),
		// Someone started again after the change: they are of before it, and what they do then is too late.
		starts("before-4", "team", after),
		pays("before-4", 9900, after.Add(time.Hour)),

		// Paying before the start is no thanks to it.
		pays("after-1", 1900, after.Add(-time.Hour)),
		starts("after-1", "team", after),
		starts("after-2", "team", after),
		pays("after-2", 900, after.Add(2*time.Hour)),
		// They checked out on their phone, before it knew who they are.
		object{"name": "checkout_started", "install": phone, "time": after.Add(time.Hour).Format(time.RFC3339Nano)},
		object{
			"name": "signed_in", "install": phone, "account": "after-2",
			"time": after.Add(2 * time.Hour).Format(time.RFC3339Nano),
		},
		starts("after-3", "team", now.Add(-time.Hour)),
		pays("after-3", 500, now.Add(-time.Minute)),

		starts("between-1", "team", before.Add(48*time.Hour)),
		pays("between-1", 9900, before.Add(49*time.Hour)),
		starts("solo-1", "solo", before),
		pays("solo-1", 9900, before.Add(time.Hour)),
		starts("team-1", "team", before),
		pays("team-1", 9900, before.Add(time.Hour)),
	)
	hidden := s.owner.post("/api/people/"+(&shop{server: s.server, owner: s.owner}).person("team-1").ID+"/hide",
		object{"hidden": true})
	expect(t, "hide our own", hidden.status, http.StatusOK)

	agent := s.agentWithToken()
	date := func(at time.Time) string { return at.Format(time.DateOnly) }
	got := compare(t, agent, object{
		"start": "signed_up", "where": object{"plan": "team"}, "goals": []string{"checkout_started", "paid"}, "days": 7,
		"ranges": []object{days(date(after), date(now)), days(date(before), date(before))},
	})
	var said []string
	for _, each := range got.Ranges {
		said = append(said, fmt.Sprintf("%s %s: %s; unfinished %s", each.From, each.To, each.Finished, each.Unfinished))
	}
	expect(t, "ranges, as they were asked for", strings.Join(said, "\n"), strings.Join([]string{
		date(after) + " " + date(now) + ": 2 checkout_started 1 0.50 paid 1 0.50 900 usd; " +
			"unfinished 1 checkout_started 0 paid 1 500 usd",
		date(before) + " " + date(before) + ": 4 checkout_started 2 0.50 paid 2 0.50 2300 usd; " +
			"unfinished 0 checkout_started 0 paid 0",
	}, "\n"))
	expect(t, "verdicts", len(got.Verdicts), 2)
	for _, verdict := range got.Verdicts {
		expect(t, "so few people differ in "+verdict.Goal, verdict.Differs, false)
		expect(t, "it says so", strings.Contains(verdict.Says, "Too few people"), true)
	}

	// One range has nothing to differ from, and a week is the window. The start is no goal of its own, so this asks who
	// paid again; what they paid at the start is still revenue.
	again := compare(t, agent, object{
		"start": "paid", "goals": []string{"paid"}, "ranges": []object{days(date(before), date(before.Add(49*time.Hour)))},
	})
	expect(t, "days", again.Days, 7)
	expect(t, "verdicts on one range", len(again.Verdicts), 0)
	expect(t, "who paid again", again.Ranges[0].Finished.String(), "4 paid 0 0.00 22100 usd")

	november := []object{days("2026-11-01", "2026-11-30")}
	for what, wrong := range map[string]object{
		"no goals":      {"start": "paid", "goals": []string{}, "ranges": november},
		"a goal's name": {"start": "paid", "goals": []string{"Paid!"}, "ranges": november},
		"a filter's name": {
			"start": "paid", "goals": []string{"paid"}, "ranges": november, "where": object{"a' OR 1=1": "x"},
		},
		"days below 1": {"start": "paid", "goals": []string{"paid"}, "ranges": november, "days": -1},
		"no ranges":    {"start": "paid", "goals": []string{"paid"}, "ranges": []object{}},
		"too many":     {"start": "paid", "goals": []string{"paid"}, "ranges": slices.Repeat(november, 11)},
		"no such day":  {"start": "paid", "goals": []string{"paid"}, "ranges": []object{days("2026-11-31", "2026-12-01")}},
		"a range reversed": {
			"start": "paid", "goals": []string{"paid"}, "ranges": []object{days("2026-11-02", "2026-11-01")},
		},
		"a day in two ranges": {"start": "paid", "goals": []string{"paid"}, "ranges": []object{
			days("2026-11-30", "2026-12-05"), days("2026-11-01", "2026-11-30"),
		}},
	} {
		if text, failed := call(t, agent, "compare", wrong); !failed || strings.Contains(text, "went wrong") {
			t.Errorf("%s: %s", what, text)
		}
	}
}

// A day is a UTC day, from its first moment to its last, in whatever time zone the server's machine is.
func TestCompareDaysAreUTC(t *testing.T) {
	t.Parallel()
	for _, zone := range []string{"Asia/Tokyo", "America/Los_Angeles"} {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			s := newStore(t, "TZ="+zone)
			for who, at := range map[string]string{
				"day-before": "2025-03-02T23:59:59Z", "first": "2025-03-03T00:00:00Z",
				"last": "2025-03-03T23:59:59Z", "day-after": "2025-03-04T00:00:00Z",
			} {
				s.events(s.backend, object{"name": "signed_up", "account": who, "time": at})
			}
			for _, who := range []string{"first", "last"} {
				s.events(s.backend, object{"name": "paid", "account": who, "time": "2025-03-04T12:00:00Z"})
			}
			got := compare(t, s.agentWithToken(), object{
				"start": "signed_up", "goals": []string{"paid"}, "ranges": []object{days("2025-03-03", "2025-03-03")},
			})
			expect(t, "who signed up that day", got.Ranges[0].Finished.String(), "2 paid 2 1.00")
		})
	}
}

// 40 of 100 against 20 of 100 is no accident; 8 of 40 against 2 of 40 may be. Nobody yet is nothing to compare with.
func TestCompareSaysWhatIsChance(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	of := func(plan, day string, people, paid int) {
		events := []object{}
		for i := range people {
			who := fmt.Sprintf("%s-%s-%d", plan, day, i)
			events = append(events, object{
				"name": "signed_up", "account": who, "time": day + "T10:00:00Z", "properties": object{"plan": plan},
			})
			if i < paid {
				events = append(events, object{"name": "paid", "account": who, "time": day + "T11:00:00Z"})
			}
		}
		s.events(s.backend, events...)
	}
	of("big", "2026-11-02", 100, 20)
	of("big", "2026-11-12", 100, 40)
	of("small", "2026-11-02", 40, 2)
	of("small", "2026-11-12", 40, 8)
	agent := s.agentWithToken()
	verdict := func(plan string, ranges ...object) (bool, string) {
		got := compare(t, agent, object{
			"start": "signed_up", "where": object{"plan": plan}, "goals": []string{"paid"}, "ranges": ranges,
		})
		return got.Verdicts[0].Differs, got.Verdicts[0].Says
	}
	before, after := days("2026-11-01", "2026-11-10"), days("2026-11-11", "2026-11-20")
	differs, says := verdict("big", before, after)
	expect(t, "a real difference", differs, true)
	expect(t, "what it is", strings.HasPrefix(says, `2026-11-11 to 2026-11-20 is higher than 2026-11-01 to 2026-11-10: `+
		`40 of 100, 40.0% against 20 of 100, 20.0%, which chance alone would rarely make (p = 0.0032).`), true)
	// Look in enough places and chance makes one like it: the same two are no news among seven.
	seven := []object{before, after}
	for _, day := range []string{"2026-11-21", "2026-11-22", "2026-11-23", "2026-11-24", "2026-11-25"} {
		of("big", day, 10, 3)
		seven = append(seven, days(day, day))
	}
	differs, _ = verdict("big", seven...)
	expect(t, "the same difference among seven ranges", differs, false)
	differs, says = verdict("small", before, after)
	expect(t, "one chance may make", differs, false)
	expect(t, "that it may", strings.Contains(says, "Too few people"), true)
	differs, says = verdict("big", before, days("2026-10-01", "2026-10-31"))
	expect(t, "a range with nobody differs", differs, false)
	expect(t, "that there is nothing", strings.HasPrefix(says, "Nothing to compare yet"), true)
}
