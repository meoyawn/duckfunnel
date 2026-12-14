package e2e_test

import (
	"database/sql"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"
)

type versionOverview struct {
	Surfaces []struct {
		Source  string
		Systems []struct {
			OS       string
			MAU      int
			Versions []struct {
				OSVersion string
				MAU       int
			}
		}
	}
	Browsers []struct {
		Browser                 string
		Visitors, DAU, WAU, MAU int
	}
}

type versionActive struct {
	Parts []struct {
		Part string
		Days []struct {
			Day           string
			DAU, WAU, MAU int
		}
	}
	Cohorts struct {
		AppVersions []string
		Systems     []struct {
			OS       string
			Installs int
			Versions map[string]int
			Releases []struct {
				OSVersion string
				Installs  int
				Versions  map[string]int
			}
		}
	}
}

type versionOnline struct {
	Browsers []struct {
		Browser string
		People  int
	}
	Sources []struct {
		Source   string
		Browsers []struct {
			Browser string
			People  int
		}
	}
	Rows []struct {
		OS        string
		OSVersion string
		Browser   string
	}
}

type timelineEvent struct {
	Name       string
	OS         *string
	OSVersion  *string
	Browser    *string
	AppVersion *string
}

type versionPerson struct {
	Events []timelineEvent
}

func ptrIs(value *string, want string) bool { return value != nil && *value == want }

func expectTimelineMatch(t *testing.T, what string, timeline versionPerson, match func(timelineEvent) bool) {
	t.Helper()
	if !slices.ContainsFunc(timeline.Events, match) {
		t.Errorf("%s: no matching event in %+v", what, timeline.Events)
	}
}

// Coarse OS versions and browsers are read from explicit fields and user agents, normalized against build fingerprints,
// and exposed across Overview, Active cohorts, Online, Attribution, timelines and agent SQL.
func TestOSVersionsAndBrowsers(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const (
		atDay1 = "2026-11-18T10:00:00Z"
		atDay2 = "2026-11-20T10:00:00Z"
		atDay3 = "2026-11-20T12:00:00Z"

		ios26Safari = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 " +
			"(KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1"
		macFirefox = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:145.0) Gecko/20100101 Firefox/145.0"
		winChrome  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"
		androidReduced = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/142.0.0.0 Mobile Safari/537.36"
		android9UA = "Mozilla/5.0 (Linux; Android 9; SM-A405FN) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/100.0.0.0 Mobile Safari/537.36"
	)

	s.events(s.web,
		// iPad in desktop mode settled to iOS 18.5; macSafari UA alone on Mac does not fabricate 10.15.
		object{
			"name": "page_viewed", "visitor": "v-ipad", "url": "https://shop.test/", "user_agent": macSafari,
			"device": "tablet", "time": atDay2,
		},
		object{
			"name": "page_viewed", "visitor": "v-mac-ff", "url": "https://shop.test/",
			"user_agent": macFirefox, "time": atDay2,
		},
		// iOS 26 Safari reports frozen 18_6 + Version/26.0.
		object{
			"name": "page_viewed", "visitor": "v-ios26", "url": "https://shop.test/",
			"user_agent": ios26Safari, "time": atDay2,
		},
		// Windows 11 Brave detected via client hints (`os_version: "11"`, `browser: "brave"`).
		object{
			"name": "page_viewed", "visitor": "v-win-brave", "url": "https://shop.test/",
			"user_agent": winChrome, "os_version": "11", "browser": "brave", "time": atDay2,
		},
		// Reduced Android UA without client hints keeps os_version empty rather than claiming Android 10.
		object{
			"name": "page_viewed", "visitor": "v-and-k", "url": "https://shop.test/",
			"user_agent": androidReduced, "time": atDay2,
		},
		// Unreduced Android 9 UA extracts Android 9.
		object{
			"name": "page_viewed", "visitor": "v-and-9", "url": "https://shop.test/",
			"user_agent": android9UA, "time": atDay2,
		},
	)

	// App installs: a1 upgrades from 0.3.16 to 0.3.17 (counts once under 0.3.17); a2 stays stuck on Android 9 v0.3.16;
	// a3 sends a vendor build fingerprint that must be dropped; a4 runs Linux Ubuntu 24.04.
	s.events(s.app,
		object{
			"name": "played", "install": "a1", "os": "android", "os_version": "14.0", "app_version": "0.3.16",
			"time": atDay1,
		},
		object{
			"name": "played", "install": "a1", "os": "android", "os_version": "14", "app_version": "0.3.17",
			"time": atDay3,
		},
		object{
			"name": "played", "install": "a2", "os": "android", "os_version": "9", "app_version": "0.3.16",
			"time": atDay2,
		},
		object{
			"name": "played", "install": "a3", "os": "android",
			"os_version": "PPR1.180610.011.A405FNXXU3ATA4", "app_version": "0.3.16", "time": atDay2,
		},
		object{
			"name": "played", "install": "a4", "os": "linux", "os_version": "Ubuntu 24.04", "app_version": "0.3.17",
			"time": atDay2,
		},
		object{
			"name": "played", "install": "w1", "user_agent": macSafari, "os_version": "26.4", "app_version": "0.3.17",
			"time": atDay2,
		},
	)

	const days = "from=2026-11-18&to=2026-11-20"
	ov := read[versionOverview](s.owner, "/api/overview?"+days)
	expectJSON(t, "web browsers on overview", ov.Browsers, `[`+
		`{"Browser":"safari","Visitors":2,"DAU":1,"WAU":1,"MAU":1},`+
		`{"Browser":"chrome","Visitors":2,"DAU":0,"WAU":0,"MAU":0},`+
		`{"Browser":"brave","Visitors":1,"DAU":0,"WAU":0,"MAU":0},`+
		`{"Browser":"firefox","Visitors":1,"DAU":0,"WAU":0,"MAU":0}]`)
	expectJSON(t, "app active systems include coarse os versions and drop build fingerprints", ov.Surfaces[0].Systems, `[`+
		`{"OS":"android","MAU":3,"Versions":[`+
		`{"OSVersion":"14","MAU":1},{"OSVersion":"9","MAU":1},{"OSVersion":"","MAU":1}]},`+
		`{"OS":"linux","MAU":1,"Versions":[{"OSVersion":"ubuntu 24.04","MAU":1}]},`+
		`{"OS":"macos","MAU":1,"Versions":[{"OSVersion":"26.4","MAU":1}]}]`)

	act := read[versionActive](s.owner, "/api/active?"+days+"&source=app&os=android&os_version=9")
	expect(t, "filtered active on android 9", act.Parts[0].Days[2].DAU, 1)

	allActive := read[versionActive](s.owner, "/api/active?"+days)
	expectJSON(t, "app versions sorted newest first", allActive.Cohorts.AppVersions, `["0.3.17","0.3.16"]`)
	expectJSON(t, "android cohort deduplicated to latest version per install", allActive.Cohorts.Systems[0], `{`+
		`"OS":"android","Installs":3,"Versions":{"0.3.16":2,"0.3.17":1},`+
		`"Releases":[`+
		`{"OSVersion":"14","Installs":1,"Versions":{"0.3.17":1}},`+
		`{"OSVersion":"9","Installs":1,"Versions":{"0.3.16":1}},`+
		`{"OSVersion":"","Installs":1,"Versions":{"0.3.16":1}}]}`)

	split := read[versionActive](s.owner, "/api/active?from=2026-11-20&to=2026-11-20&split=os_version")
	var splitParts []string
	for _, part := range split.Parts {
		splitParts = append(splitParts, part.Part)
	}
	expectJSON(t, "split by os_version", splitParts,
		`["android","android 14","android 9","linux ubuntu 24.04","macos 26.4"]`)

	byVer := read[attribution](s.owner, "/api/attribution?by=os_version&"+days)
	expect(t, "attribution by os_version has rows", len(byVer.Rows) > 0, true)

	// Person timeline surfaces osVersion, browser, appVersion.
	timeline := versionPerson{Events: read[[]timelineEvent](s.owner, "/api/recent")}
	expectTimelineMatch(t, "timeline has windows 11 brave", timeline, func(ev timelineEvent) bool {
		return ptrIs(ev.Browser, "brave") && ptrIs(ev.OSVersion, "11")
	})
	expectTimelineMatch(t, "timeline has android 9 v0.3.16", timeline, func(ev timelineEvent) bool {
		return ptrIs(ev.OS, "android") && ptrIs(ev.OSVersion, "9") && ptrIs(ev.AppVersion, "0.3.16")
	})

	// Online presence carries osVersion and browser.
	s.here(s.web, object{"visitor": "v-live", "user_agent": winChrome, "os_version": "11", "browser": "brave"})
	s.here(s.phones, object{"install": "i-live", "os": "ios", "os_version": "18.5"})
	live := read[versionOnline](s.owner, "/api/online")
	expectJSON(t, "online browsers", live.Browsers, `[{"Browser":"brave","People":1}]`)
	expectJSON(t, "online rows carry osVersion and browser", live.Rows, `[`+
		`{"OS":"ios","OSVersion":"18.5","Browser":""},`+
		`{"OS":"windows","OSVersion":"11","Browser":"brave"}]`)

	// Agent SQL snapshot exposes os_version without vendor fingerprints.
	token := parse[struct{ Token string }](t, []byte(s.admin("token", "--name", "sql"))).Token
	agent := s.agent(token)
	rows, failed := query(t, agent,
		`SELECT os, coalesce(os_version, ''), coalesce(browser, '') FROM events WHERE source = 'web' ORDER BY 1, 2, 3`)
	expect(t, "agent SQL failed", failed, false)
	expect(t, "agent SQL web os/version/browser", rows,
		`[["android","","chrome"],["android","9","chrome"],["ios","18.5","safari"],["ios","26","safari"],`+
			`["macos","","firefox"],["windows","11","brave"]]`)
}

// A pre-os_version DuckDB warehouse (with the old 24-column events table and dependent activity view) migrates cleanly
// in place on startup without losing existing rows.
func TestWarehouseMigrationAddsOSVersion(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	dbPath := filepath.Join(data, "events.duckdb")
	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	const oldSchema = `
		CREATE TABLE events (
		  id UUID NOT NULL, "time" TIMESTAMP NOT NULL, received TIMESTAMP NOT NULL, source VARCHAR NOT NULL,
		  "name" VARCHAR NOT NULL, person UUID NOT NULL, install VARCHAR, visitor VARCHAR, path VARCHAR,
		  channel VARCHAR, referrer VARCHAR, utm_source VARCHAR, utm_medium VARCHAR, utm_campaign VARCHAR,
		  utm_term VARCHAR, utm_content VARCHAR, country VARCHAR, os VARCHAR, browser VARCHAR, device VARCHAR,
		  app_version VARCHAR, amount BIGINT, currency VARCHAR, properties VARCHAR
		);
		CREATE TABLE people (
		  id UUID PRIMARY KEY, account VARCHAR, first_seen TIMESTAMP NOT NULL, touched TIMESTAMP,
		  channel VARCHAR, referrer VARCHAR, utm_source VARCHAR, utm_medium VARCHAR, utm_campaign VARCHAR,
		  utm_term VARCHAR, utm_content VARCHAR, landing VARCHAR, country VARCHAR, hidden BOOLEAN NOT NULL DEFAULT false
		);
		CREATE TABLE aliases (
		  kind VARCHAR NOT NULL, "value" VARCHAR NOT NULL, person UUID NOT NULL, added TIMESTAMP NOT NULL,
		  PRIMARY KEY (kind, "value")
		);
		CREATE TABLE merges (person UUID PRIMARY KEY, into_person UUID NOT NULL);
		CREATE VIEW activity AS
		  SELECT e.* EXCLUDE (person), coalesce(m.into_person, e.person) AS person
		  FROM events AS e LEFT JOIN merges AS m ON m.person = e.person
		  LEFT JOIN people AS p ON p.id = coalesce(m.into_person, e.person) WHERE p.hidden IS NOT TRUE;
		INSERT INTO people (id, account, first_seen, hidden) VALUES (
		  '11111111-1111-1111-1111-111111111111', 'a1', '2026-11-01T00:00:00Z', false
		);
		INSERT INTO aliases VALUES ('account', 'a1', '11111111-1111-1111-1111-111111111111', '2026-11-01T00:00:00Z');
		INSERT INTO events (
		  id, "time", received, source, "name", person, install, os, device, app_version
		) VALUES (
		  '22222222-2222-2222-2222-222222222222', '2026-11-01T10:00:00Z', '2026-11-01T10:00:01Z',
		  'app', 'played', '11111111-1111-1111-1111-111111111111', 'old-install', 'android', 'phone', '0.3.16'
		);`
	if _, err := db.ExecContext(t.Context(), oldSchema); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s := &server{t: t, data: data}
	s.start()
	t.Cleanup(func() { s.stop(syscall.SIGTERM) })
	owner := s.owner()
	s.adminWith(config, "config")
	app := s.client("app", "server")
	s.events(app, object{
		"name": "played", "install": "new-install", "os": "android", "os_version": "14", "app_version": "0.3.17",
		"time": "2026-11-20T10:00:00Z",
	})

	act := read[versionActive](owner, "/api/active?from=2026-11-01&to=2026-11-20")
	expectJSON(t, "migrated db combines old and new events in cohorts", act.Cohorts.Systems[0], `{`+
		`"OS":"android","Installs":2,"Versions":{"0.3.16":1,"0.3.17":1},`+
		`"Releases":[`+
		`{"OSVersion":"14","Installs":1,"Versions":{"0.3.17":1}},`+
		`{"OSVersion":"","Installs":1,"Versions":{"0.3.16":1}}]}`)

	token := parse[struct{ Token string }](t, []byte(s.admin("token", "--name", "sql"))).Token
	agent := s.agent(token)
	rows, failed := query(t, agent, `SELECT app_version, coalesce(os_version, '') FROM events ORDER BY "time"`)
	expect(t, "query migrated events failed", failed, false)
	expect(t, "migrated snapshot rows", rows, `[["0.3.16",""],["0.3.17","14"]]`)
}
