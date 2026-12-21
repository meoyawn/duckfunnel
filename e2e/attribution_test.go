package e2e_test

import (
	"fmt"
	"net/http"
	"testing"
)

type money struct {
	Currency string
	Amount   int
}

type ranked struct {
	Sort string
	Rows []struct {
		Origin  string
		Unknown bool
		Channel string
		People  []int
		Paying  int
		Revenue []money
		Links   []struct {
			Referrer, Source string
			People           []int
		}
	}
}

// rows says each row as its origin, channel, people who entered, people who paid and what they paid.
func (r ranked) rows() []string {
	said := []string{}
	for _, row := range r.Rows {
		name := row.Origin
		if row.Unknown {
			name = "unknown"
		}
		said = append(said, fmt.Sprintf("%s %s %d %d %v", name, row.Channel, row.People[0], row.Paying, row.Revenue))
	}
	return said
}

// What people paid in the range goes to where they first came from, whenever that was, and adds up to the range's
// revenue: whoever paid with no first visit on record is the unknown row, last. So is whoever signed up or paid before
// any visit of theirs was recorded: a customer coming back to the site later did not come by that visit.
func TestAttributionRevenue(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.events(s.web,
		visit("g1", "2026-11-01T10:00:00Z", "https://shop.test/", "https://www.google.com/"),
		visit("g2", "2026-11-02T10:00:00Z", "https://shop.test/", "https://www.google.com/"),
		// Came before the range and paid in it.
		visit("g3", "2026-10-15T10:00:00Z", "https://shop.test/", "https://www.google.com/"),
		visit("d1", "2026-11-03T10:00:00Z", "https://shop.test/", "https://duckduckgo.com/"),
		// The tag the assistant puts on its links, whether or not the browser also said where it came from.
		visit("c1", "2026-11-03T10:00:00Z", "https://shop.test/?utm_source=chatgpt.com", ""),
		visit("c2", "2026-11-03T11:00:00Z", "https://shop.test/?utm_source=chatgpt.com", "https://chatgpt.com/"),
		visit("c3", "2026-11-03T12:00:00Z", "https://shop.test/?utm_source=chatgpt.com", ""),
	)
	for i := range 5 {
		s.events(s.web, visit(fmt.Sprintf("direct-%d", i), "2026-11-04T10:00:00Z", "https://shop.test/", ""))
	}
	paid := func(account string, amount int, at string) object {
		return object{"name": "paid", "account": account, "amount": amount, "currency": "usd", "time": at}
	}
	for _, each := range []string{"g1", "g2", "g3", "d1", "c1"} {
		s.events(s.backend, object{
			"name": "signed_up", "visitor": each, "account": "a-" + each, "time": "2026-11-04T12:00:00Z",
		})
	}
	s.events(s.backend,
		paid("a-g1", 2000, "2026-11-05T10:00:00Z"),
		paid("a-g2", 1000, "2026-11-06T10:00:00Z"),
		// Refunded in full: paid nothing in the end.
		paid("a-g2", -1000, "2026-11-20T10:00:00Z"),
		paid("a-g3", 500, "2026-11-08T10:00:00Z"),
		paid("a-d1", 1900, "2026-11-08T10:00:00Z"),
		paid("a-c1", 1900, "2026-11-09T10:00:00Z"),
		// Paid before the range, after coming.
		paid("a-g3", 1900, "2026-10-20T10:00:00Z"),
		// Nobody saw how this one came.
		object{"name": "signed_up", "account": "a-u", "time": "2026-11-10T10:00:00Z"},
		paid("a-u", 5000, "2026-11-10T11:00:00Z"),
		object{"name": "signed_up", "account": "a-r", "time": "2026-11-10T10:00:00Z"},
		paid("a-r", 3000, "2026-11-11T10:00:00Z"),
	)
	// The customer comes back to their account, straight from the address bar.
	s.events(s.web, visit("r1", "2026-11-25T10:00:00Z", "https://shop.test/account", ""))
	s.events(s.backend, object{"name": "signed_in", "visitor": "r1", "account": "a-r", "time": "2026-11-25T10:00:01Z"})

	got := read[ranked](s.owner, "/api/attribution?by=source&"+november)
	expect(t, "ranked by revenue when the range has some", got.Sort, "revenue")
	expectJSON(t, "the most revenue first, then the most people, and the unknown last", got.rows(), `[`+
		`"google.com search 2 2 [{usd 2500}]",`+
		`"chatgpt.com ai 3 1 [{usd 1900}]",`+
		`"duckduckgo.com search 1 1 [{usd 1900}]",`+
		`" direct 5 0 []",`+
		`"unknown  1 2 [{usd 8000}]"]`)

	overview := read[struct{ Revenue []money }](s.owner, "/api/overview?"+november)
	total := 0
	for _, row := range got.Rows {
		for _, each := range row.Revenue {
			total += each.Amount
		}
	}
	expectJSON(t, "the range's revenue", overview.Revenue, `[{"Currency":"usd","Amount":14300}]`)
	expect(t, "the rows add up to it", total, 14300)

	byPeople := read[ranked](s.owner, "/api/attribution?by=source&sort=people&"+november)
	expectJSON(t, "ranked by people when asked", byPeople.rows(), `[`+
		`" direct 5 0 []",`+
		`"chatgpt.com ai 3 1 [{usd 1900}]",`+
		`"google.com search 2 2 [{usd 2500}]",`+
		`"duckduckgo.com search 1 1 [{usd 1900}]",`+
		`"unknown  1 2 [{usd 8000}]"]`)
	byPaying := read[ranked](s.owner, "/api/attribution?by=source&sort=paying&"+november)
	expect(t, "ranked by who paid", byPaying.rows()[0], "google.com search 2 2 [{usd 2500}]")

	channels := read[ranked](s.owner, "/api/attribution?by=channel&"+november)
	for _, row := range channels.Rows {
		if row.Origin == "ai" {
			expectJSON(t, "one link, with the referrer or without", row.Links,
				`[{"Referrer":"","Source":"chatgpt.com","People":[3,0,0,0]}]`)
		}
	}
	expect(t, "nothing to rank by",
		s.owner.get("/api/attribution?sort=price&"+november).status, http.StatusBadRequest)
}
