package e2e_test

import (
	"fmt"
	"net/http"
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
	Groups []struct {
		Group                string
		NoValue              bool
		Finished, Unfinished outcome
	}
	Verdicts []struct {
		Goal    string
		Differs bool
		Says    string
	}
}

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
	old := now.Add(-30 * 24 * time.Hour)
	starts := func(who, sequence, variant string, at time.Time) object {
		properties := object{"sequence": sequence}
		if variant != "" {
			properties["variant"] = variant
		}
		return object{
			"name": "sequence_started", "account": who, "time": at.Format(time.RFC3339Nano), "properties": properties,
		}
	}
	does := func(who, name string, at time.Time) object {
		return object{"name": name, "account": who, "time": at.Format(time.RFC3339Nano)}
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
		starts("quick-1", "welcome", "quick", old),
		does("quick-1", "checkout_started", old.Add(time.Minute)),
		pays("quick-1", 1900, old.Add(time.Hour)),
		// The renewal is after the window, so neither the money nor a second payment counts.
		pays("quick-1", 1900, old.Add(window+time.Hour)),
		starts("quick-2", "welcome", "quick", old),
		pays("quick-2", 1900, old.Add(time.Hour)),
		pays("quick-2", -1500, old.Add(2*time.Hour)),
		// A window ends as it says: at its last moment, it is over.
		starts("quick-3", "welcome", "quick", old),
		does("quick-3", "checkout_started", old.Add(window)),
		starts("quick-4", "welcome", "quick", old),
		does("quick-4", "checkout_started", old.Add(window-time.Second)),

		// Paying before the start is no thanks to it.
		pays("hour-1", 1900, old.Add(-time.Hour)),
		starts("hour-1", "welcome", "hour", old),
		starts("hour-2", "welcome", "hour", old),
		// Someone started again, in another variant: the first start has them.
		starts("hour-2", "welcome", "quick", old.Add(time.Hour)),
		pays("hour-2", 900, old.Add(2*time.Hour)),
		// They checked out on their phone, before it knew who they are.
		object{"name": "checkout_started", "install": phone, "time": old.Add(time.Hour).Format(time.RFC3339Nano)},
		object{
			"name": "signed_in", "install": phone, "account": "hour-2",
			"time": old.Add(2 * time.Hour).Format(time.RFC3339Nano),
		},
		starts("hour-3", "welcome", "hour", now.Add(-time.Hour)),
		pays("hour-3", 500, now.Add(-time.Minute)),

		starts("nobody-1", "welcome", "nothing", old),
		starts("older-1", "welcome", "", old),
		starts("other-1", "goodbye", "quick", old),
		pays("other-1", 9900, old.Add(time.Hour)),
		starts("team-1", "welcome", "quick", old),
		pays("team-1", 9900, old.Add(time.Hour)),
	)
	hidden := s.owner.post("/api/people/"+(&shop{server: s.server, owner: s.owner}).person("team-1").ID+"/hide",
		object{"hidden": true})
	expect(t, "hide our own", hidden.status, http.StatusOK)

	agent := s.agentWithToken()
	days := object{"from": old.Add(-24 * time.Hour).Format(time.DateOnly), "to": now.Format(time.DateOnly)}
	got := compare(t, agent, object{
		"start": "sequence_started", "where": object{"sequence": "welcome"}, "by": "variant",
		"goals": []string{"checkout_started", "paid"}, "days": 7, "from": days["from"], "to": days["to"],
	})
	var said []string
	for _, group := range got.Groups {
		name := group.Group
		if group.NoValue {
			name = "no value"
		}
		said = append(said, fmt.Sprintf("%s: %s; unfinished %s", name, group.Finished, group.Unfinished))
	}
	expect(t, "groups", strings.Join(said, "\n"), strings.Join([]string{
		"quick: 4 checkout_started 2 0.50 paid 2 0.50 2300 usd; unfinished 0 checkout_started 0 paid 0",
		"hour: 2 checkout_started 1 0.50 paid 1 0.50 900 usd; unfinished 1 checkout_started 0 paid 1 500 usd",
		"nothing: 1 checkout_started 0 0.00 paid 0 0.00; unfinished 0 checkout_started 0 paid 0",
		"no value: 1 checkout_started 0 0.00 paid 0 0.00; unfinished 0 checkout_started 0 paid 0",
	}, "\n"))
	for _, verdict := range got.Verdicts {
		expect(t, "so few people differ in "+verdict.Goal, verdict.Differs, false)
		expect(t, "it says so", strings.Contains(verdict.Says, "Too few people"), true)
	}

	// Without a property everyone is one group, a week is the window, and there is nothing to judge.
	all := compare(t, agent, object{
		"start": "sequence_started", "goals": []string{"paid"}, "from": days["from"], "to": days["to"],
	})
	expect(t, "days", all.Days, 7)
	expect(t, "groups of everyone", len(all.Groups), 1)
	expect(t, "everyone", all.Groups[0].Finished.String(), "9 paid 4 0.44 13100 usd")
	expect(t, "verdicts on everyone", len(all.Verdicts), 0)

	// The start is no goal of its own, so this asks who paid again; what they paid at the start is still revenue.
	again := compare(t, agent, object{
		"start": "paid", "goals": []string{"paid"}, "from": days["from"], "to": days["to"],
	})
	expect(t, "who paid again", again.Groups[0].Finished.String(), "5 paid 0 0.00 15000 usd")

	for what, wrong := range map[string]object{
		"no goals":         {"start": "paid", "goals": []string{}},
		"a goal's name":    {"start": "paid", "goals": []string{"Paid!"}},
		"a property's":     {"start": "paid", "goals": []string{"paid"}, "by": "a.b[0]"},
		"a filter's":       {"start": "paid", "goals": []string{"paid"}, "where": object{"a' OR 1=1": "x"}},
		"days below 1":     {"start": "paid", "goals": []string{"paid"}, "days": -1},
		"a range reversed": {"start": "paid", "goals": []string{"paid"}, "from": "2026-11-02", "to": "2026-11-01"},
	} {
		if text, failed := call(t, agent, "compare", wrong); !failed || strings.Contains(text, "went wrong") {
			t.Errorf("%s: %s", what, text)
		}
	}
}

// 40 of 100 against 20 of 100 is no accident; 8 of 40 against 2 of 40 may be, and more so among more groups.
func TestCompareSaysWhatIsChance(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	of := func(sequence, variant string, people, paid int) {
		events := []object{}
		for i := range people {
			who := fmt.Sprintf("%s-%s-%d", sequence, variant, i)
			events = append(events, object{
				"name": "sequence_started", "account": who, "time": "2026-11-02T10:00:00Z",
				"properties": object{"sequence": sequence, "variant": variant},
			})
			if i < paid {
				events = append(events, object{"name": "paid", "account": who, "time": "2026-11-03T10:00:00Z"})
			}
		}
		s.events(s.backend, events...)
	}
	of("big", "quick", 100, 40)
	of("big", "hour", 100, 20)
	of("small", "quick", 40, 8)
	of("small", "hour", 40, 2)
	agent := s.agentWithToken()
	verdict := func(sequence string) (bool, string) {
		got := compare(t, agent, object{
			"start": "sequence_started", "where": object{"sequence": sequence}, "by": "variant",
			"goals": []string{"paid"}, "from": "2026-11-01", "to": "2026-11-30",
		})
		return got.Verdicts[0].Differs, got.Verdicts[0].Says
	}
	differs, says := verdict("big")
	expect(t, "a real difference", differs, true)
	expect(t, "what it is", strings.HasPrefix(says, `"quick" is higher than "hour": 40 of 100, 40.0% against `+
		`20 of 100, 20.0%, which chance alone would rarely make (p = 0.0032).`), true)
	differs, says = verdict("small")
	expect(t, "one chance may make", differs, false)
	expect(t, "that it may", strings.Contains(says, "Too few people"), true)
}
