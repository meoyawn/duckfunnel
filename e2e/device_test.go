package e2e_test

import (
	"maps"
	"net/http"
	"testing"
)

// What browsers say they are.
const (
	iPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) " +
		"Version/18.5 Mobile/15E148 Safari/604.1"
	androidPhone = "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/142.0.0.0 Mobile Safari/537.36"
	androidTablet = "Mozilla/5.0 (Linux; Android 15; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/142.0.0.0 Safari/537.36"
	// Safari on a Mac, and on an iPad, which says the same.
	macSafari = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) " +
		"Version/18.5 Safari/605.1.15"
	samsungTV = "Mozilla/5.0 (SMART-TV; LINUX; Tizen 8.0) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"SamsungBrowser/7.0 Chrome/120.0.6099.5 TV Safari/537.36"
	xbox = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; Xbox; Xbox One) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/142.0.0.0 Safari/537.36 Edg/142.0.0.0"
)

type overviewDevices struct {
	Devices []struct {
		Device             string
		Visitors, DAU, MAU int
	}
	DailyVisitors []struct {
		Day     string
		Devices map[string]int
	}
}

// Visitors and active people are each on a phone, a tablet, a desktop or something else, and the dashboard says which.
func TestDevices(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	at := "2026-11-20T10:00:00Z"
	seen := func(visitor, agent string, more object) object {
		event := visit(visitor, at, "https://shop.test/", "")
		event["user_agent"] = agent
		maps.Copy(event, more)
		return event
	}
	s.events(s.web,
		seen("iphone", iPhone, nil),
		seen("pixel", androidPhone, nil),
		seen("galaxy-tab", androidTablet, nil),
		// The page knows it is on an iPad, which its user agent does not say.
		seen("ipad", macSafari, object{"device": "tablet"}),
		seen("mac", macSafari, nil),
		seen("tv", samsungTV, nil),
		seen("xbox", xbox, nil),
	)
	s.events(s.app,
		object{"name": "played", "install": "ipad-app", "os": "ios", "device": "tablet", "time": at},
		// A computer's system says it is a desktop.
		object{"name": "played", "install": "mac-app", "os": "macos", "time": at},
		// An app from before devices were said.
		object{"name": "played", "install": "old-app", "os": "android", "time": at},
	)

	const days = "from=2026-11-01&to=2026-11-20"
	got := read[overviewDevices](s.owner, "/api/projects/shop/overview?"+days)
	expectJSON(t, "in a hand, on a desk, the rest", got.Devices, `[`+
		`{"Device":"phone","Visitors":2,"DAU":0,"MAU":0},`+
		`{"Device":"tablet","Visitors":2,"DAU":1,"MAU":1},`+
		`{"Device":"desktop","Visitors":1,"DAU":1,"MAU":1},`+
		`{"Device":"tv","Visitors":1,"DAU":0,"MAU":0},`+
		`{"Device":"other","Visitors":1,"DAU":0,"MAU":0},`+
		`{"Device":"","Visitors":0,"DAU":1,"MAU":1}]`)
	expectJSON(t, "visitors on the day, by device", got.DailyVisitors[19],
		`{"Day":"2026-11-20","Devices":{"desktop":1,"other":1,"phone":2,"tablet":2,"tv":1}}`)
	expectJSON(t, "a day nobody came", got.DailyVisitors[0], `{"Day":"2026-11-01","Devices":{}}`)

	var parts []string
	for _, part := range s.active("from=2026-11-20&to=2026-11-20&split=device").Parts {
		parts = append(parts, part.Part)
	}
	expectJSON(t, "active by device", parts, `["desktop","tablet",""]`)
	tablets := s.active("from=2026-11-20&to=2026-11-20&device=tablet").Parts[0].Days[0]
	expect(t, "active on a tablet", tablets.MAU, 1)

	first := map[string]int{}
	for _, row := range read[attribution](s.owner, "/api/projects/shop/attribution?by=device&"+days).Rows {
		first[row.Origin] = row.People[0]
	}
	expectJSON(t, "by the device they first came on", first,
		`{"desktop":1,"other":1,"phone":2,"tablet":2,"tv":1}`)

	wrong := s.send(s.web, "/v1/events", object{"events": []object{{
		"id": "fridge", "name": "page_viewed", "visitor": "v1", "device": "fridge",
	}}})
	expect(t, "a device there is not", wrong.status, http.StatusBadRequest)
}

type onlineDevices struct {
	Devices []struct {
		Device string
		People int
	}
	Sources []struct {
		Source  string
		Systems []struct {
			OS     string
			People int
		}
		Devices []struct {
			Device string
			People int
		}
	}
	Rows []struct{ Device string }
}

// Who is here now, on what.
func TestOnlineDevices(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.here(s.web, object{"visitor": "v1", "user_agent": iPhone})
	s.here(s.web, object{"visitor": "v2", "user_agent": macSafari, "device": "tablet"})
	s.here(s.phones, object{"install": "i1", "os": "macos"})
	s.here(s.phones, object{"install": "i2", "os": "android"})

	got := read[onlineDevices](s.owner, "/api/projects/shop/online")
	expectJSON(t, "everyone, by device", got.Devices, `[`+
		`{"Device":"","People":1},{"Device":"desktop","People":1},`+
		`{"Device":"phone","People":1},{"Device":"tablet","People":1}]`)
	expectJSON(t, "each surface, by device, and an iPad on iOS", got.Sources, `[`+
		`{"Source":"phones","Systems":[{"OS":"android","People":1},{"OS":"macos","People":1}],`+
		`"Devices":[{"Device":"","People":1},{"Device":"desktop","People":1}]},`+
		`{"Source":"web","Systems":[{"OS":"ios","People":2}],`+
		`"Devices":[{"Device":"phone","People":1},{"Device":"tablet","People":1}]}]`)
	expect(t, "rows say it too", len(got.Rows), 4)

	wrong := s.send(s.phones, "/v1/online", object{"install": "i1", "device": "fridge"})
	expect(t, "a device there is not", wrong.status, http.StatusBadRequest)
}
