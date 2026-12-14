package warehouse

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/meoyawn/duckfunnel/internal/domain"
)

const (
	daysInWeek  = 7
	daysInMonth = 28
	day         = 24 * time.Hour
	dateFormat  = "2006-01-02"
	maxRows     = 500
	maxLinks    = 50
)

// Range is whole UTC days, both ends included.
type Range struct {
	From time.Time
	To   time.Time
}

// NewRange parses two dates.
func NewRange(from, to string) (Range, error) {
	start, err := time.Parse(dateFormat, from)
	if err != nil {
		return Range{}, fmt.Errorf("from %q must be a date like 2026-11-30", from)
	}
	end, err := time.Parse(dateFormat, to)
	if err != nil {
		return Range{}, fmt.Errorf("to %q must be a date like 2026-11-30", to)
	}
	if end.Before(start) {
		return Range{}, fmt.Errorf("to %q is before from %q", to, from)
	}
	const longest = 5 * 366 * day
	if end.Sub(start) > longest {
		return Range{}, fmt.Errorf("from %q to %q is longer than 5 years", from, to)
	}
	return Range{start, end}, nil
}

// LastDays is the range that ends today.
func LastDays(days int) Range {
	today := time.Now().UTC().Truncate(day)
	return Range{today.Add(-time.Duration(days-1) * day), today}
}

// end is the first moment after the range.
func (r Range) end() time.Time { return r.To.Add(day) }

// Previous is the range of the same length right before.
func (r Range) Previous() Range {
	length := r.end().Sub(r.From)
	return Range{r.From.Add(-length), r.From.Add(-day)}
}

// in is a placeholder list for a condition, with its values; an empty list matches nothing.
func in(values []string) (string, []any) {
	if len(values) == 0 {
		return "(NULL)", nil
	}
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?, ", len(values)), ", ") + ")", args
}

// ActiveDay is how many people were active on a day, and in the 7 and 28 days that end with it.
type ActiveDay struct {
	Day string `json:"day"`
	DAU int64  `json:"dau"`
	WAU int64  `json:"wau"`
	MAU int64  `json:"mau"`
}

// Surface is where people use the product. What it leaves out, it does not narrow.
type Surface struct {
	Source    string
	OS        string
	OSVersion string
	Browser   string
	Device    string
}

// Split is what active people can be split by, over time.
type Split struct{ value string }

// NewSplitFromValue parses a submitted split; nothing does not split.
func NewSplitFromValue(value string) (Split, error) {
	switch value {
	case byNothing, bySource, byOS, byOSVersion, byBrowser, byDevice, byAppVer:
		return Split{value}, nil
	default:
		return Split{}, fmt.Errorf(
			"split %q is not one of source, os, os_version, browser, device, app_version", value)
	}
}

// column is what an event is in.
func (s Split) column() string {
	switch s.value {
	case bySource:
		return "source"
	case byOS:
		return "coalesce(os, '')"
	case byOSVersion:
		return `CASE WHEN os IS NULL AND os_version IS NULL THEN '' WHEN os_version IS NULL THEN os ` +
			`WHEN os IS NULL THEN os_version ELSE os || ' ' || os_version END`
	case byBrowser:
		return "coalesce(browser, '')"
	case byDevice:
		return "coalesce(device, '')"
	case byAppVer:
		return "coalesce(app_version, '')"
	default:
		return "''"
	}
}

// ActivePart is the active people of one part of a split, or everyone of none.
type ActivePart struct {
	Part string      `json:"part"`
	Days []ActiveDay `json:"days"`
}

// Active counts active people of a surface per day, once each however many devices they use. Split by where they
// were, someone who was active in two parts is in both, so parts overlap and do not add up to everyone.
func (w *Warehouse) Active(
	ctx context.Context, events []string, on Surface, by Split, r Range,
) ([]ActivePart, error) {
	list, args := in(events)
	parts := "SELECT DISTINCT part FROM days"
	if by.value == byNothing {
		parts = "SELECT '' AS part"
	}
	query := `
		WITH days AS (
		  SELECT DISTINCT person, ` + by.column() + ` AS part, "time"::DATE AS day FROM activity
		  WHERE "name" IN ` + list + ` AND (? = '' OR source = ?) AND (? = '' OR os = ?)
		    AND (? = '' OR os_version = ?) AND (? = '' OR browser = ?) AND (? = '' OR device = ?)
		    AND "time" >= ? AND "time" < ?
		),
		parts AS (` + parts + `),
		gaps AS (SELECT part, day, lead(day) OVER (PARTITION BY person, part ORDER BY day) AS again FROM days),
		-- Each active day covers the window that starts with it, until the person is active again.
		deltas AS (
		  SELECT part, day, 1 AS d1, 1 AS d7, 1 AS d28 FROM gaps
		  UNION ALL SELECT part, day + 1, -1, 0, 0 FROM gaps
		  UNION ALL SELECT part, least(day + 7, coalesce(again, day + 7)), 0, -1, 0 FROM gaps
		  UNION ALL SELECT part, least(day + 28, coalesce(again, day + 28)), 0, 0, -1 FROM gaps
		),
		calendar AS (SELECT unnest(range(?::DATE, ?::DATE, INTERVAL 1 DAY))::DATE AS day),
		totals AS (
		  SELECT p.part, c.day,
		    coalesce(sum(d.d1), 0) AS d1, coalesce(sum(d.d7), 0) AS d7, coalesce(sum(d.d28), 0) AS d28
		  FROM parts AS p CROSS JOIN calendar AS c
		  LEFT JOIN deltas AS d ON d.day = c.day AND d.part = p.part GROUP BY p.part, c.day
		)
		SELECT part, strftime(day, '%Y-%m-%d'),
		  (sum(d1) OVER w)::BIGINT, (sum(d7) OVER w)::BIGINT, (sum(d28) OVER w)::BIGINT
		FROM totals WINDOW w AS (PARTITION BY part ORDER BY day) ORDER BY part = '', part, day`
	start := r.From.Add(-(daysInMonth - 1) * day)
	args = append(args, on.Source, on.Source, on.OS, on.OS, on.OSVersion, on.OSVersion,
		on.Browser, on.Browser, on.Device, on.Device, start, r.end(),
		start.Format(dateFormat), r.end().Format(dateFormat))
	type row struct {
		part string
		day  ActiveDay
	}
	all, err := collect(ctx, w.db, query, args, func(rows *sql.Rows, each *row) error {
		return rows.Scan(&each.part, &each.day.Day, &each.day.DAU, &each.day.WAU, &each.day.MAU)
	})
	if err != nil {
		return nil, fmt.Errorf("active people: %w", err)
	}
	found := []ActivePart{}
	for _, each := range all {
		if len(found) == 0 || found[len(found)-1].Part != each.part {
			found = append(found, ActivePart{each.part, []ActiveDay{}})
		}
		last := &found[len(found)-1]
		last.Days = append(last.Days, each.day)
	}
	for i := range found {
		// The days before the range only fill its windows.
		found[i].Days = found[i].Days[min(len(found[i].Days), daysInMonth-1):]
	}
	return found, nil
}

// SourceActive is a surface's share of the active people. A person on two surfaces is in both.
type SourceActive struct {
	Source string `json:"source"`
	DAU    int64  `json:"dau"`
	WAU    int64  `json:"wau"`
	MAU    int64  `json:"mau"`
	// Systems splits the surface by operating system. A person on two systems is in both.
	Systems []SystemActive `json:"systems"`
	// Several is how many of the surface's people are on two systems or more, so that the split can be checked.
	Several SystemActive `json:"several"`
}

// SystemActive is an operating system's share of a surface.
type SystemActive struct {
	OS       string          `json:"os"`
	DAU      int64           `json:"dau"`
	WAU      int64           `json:"wau"`
	MAU      int64           `json:"mau"`
	Versions []VersionActive `json:"versions,omitempty"`
}

// VersionActive is a coarse OS release's share of a surface's operating system.
type VersionActive struct {
	OSVersion string `json:"osVersion"`
	DAU       int64  `json:"dau"`
	WAU       int64  `json:"wau"`
	MAU       int64  `json:"mau"`
}

// ActiveBySource counts the active people of each surface on one day.
func (w *Warehouse) ActiveBySource(ctx context.Context, events []string, on time.Time) ([]SourceActive, error) {
	type row struct {
		source    string
		whole     bool
		wholeOS   bool
		osVersion string
		system    SystemActive
	}
	list, args := in(events)
	query := `
		SELECT source, grouping(os) = 1 AS whole, grouping(os_version) = 1 AS whole_os,
		  coalesce(os, ''), coalesce(os_version, ''),
		  count(DISTINCT person) FILTER ("time" >= ?) AS dau, count(DISTINCT person) FILTER ("time" >= ?) AS wau,
		  count(DISTINCT person) AS mau
		FROM activity WHERE "name" IN ` + list + ` AND "time" >= ? AND "time" < ?
		GROUP BY GROUPING SETS ((source), (source, os), (source, os, os_version))
		ORDER BY whole DESC, whole_os DESC, mau DESC, 1, 4, 5`
	all := append([]any{on, on.Add(-(daysInWeek - 1) * day)}, args...)
	all = append(all, on.Add(-(daysInMonth-1)*day), on.Add(day))
	rows, err := collect(ctx, w.db, query, all, func(rows *sql.Rows, each *row) error {
		return rows.Scan(&each.source, &each.whole, &each.wholeOS, &each.system.OS, &each.osVersion,
			&each.system.DAU, &each.system.WAU, &each.system.MAU)
	})
	if err != nil {
		return nil, fmt.Errorf("active people by source: %w", err)
	}
	found := []SourceActive{}
	for _, each := range rows {
		if each.whole {
			found = append(found, SourceActive{
				Source: each.source, DAU: each.system.DAU, WAU: each.system.WAU, MAU: each.system.MAU,
				Systems: []SystemActive{},
			})
			continue
		}
		src := of(found, each.source)
		if each.wholeOS {
			src.Systems = append(src.Systems, each.system)
			continue
		}
		sys := systemOf(src.Systems, each.system.OS)
		sys.Versions = append(sys.Versions, VersionActive{
			OSVersion: each.osVersion, DAU: each.system.DAU, WAU: each.system.WAU, MAU: each.system.MAU,
		})
	}
	trimEmptyVersions(found)
	return found, w.addSeveral(ctx, events, on, found)
}

func of(all []SourceActive, source string) *SourceActive {
	return &all[slices.IndexFunc(all, func(each SourceActive) bool { return each.Source == source })]
}

func systemOf(all []SystemActive, osName string) *SystemActive {
	return &all[slices.IndexFunc(all, func(each SystemActive) bool { return each.OS == osName })]
}

func trimEmptyVersions(sources []SourceActive) {
	for i := range sources {
		for j := range sources[i].Systems {
			sys := &sources[i].Systems[j]
			if !slices.ContainsFunc(sys.Versions, func(v VersionActive) bool { return v.OSVersion != "" }) {
				sys.Versions = nil
				continue
			}
			slices.SortFunc(sys.Versions, func(a, b VersionActive) int {
				return compareReleaseDesc(a.OSVersion, b.OSVersion, a.MAU, b.MAU)
			})
		}
	}
}

func (w *Warehouse) addSeveral(ctx context.Context, events []string, on time.Time, into []SourceActive) error {
	list, args := in(events)
	query := `
		SELECT source, count(*) FILTER (d1 > 1), count(*) FILTER (d7 > 1), count(*) FILTER (d28 > 1)
		FROM (
		  SELECT source, person, count(DISTINCT os) FILTER ("time" >= ?) AS d1,
		    count(DISTINCT os) FILTER ("time" >= ?) AS d7, count(DISTINCT os) AS d28
		  FROM activity WHERE "name" IN ` + list + ` AND "time" >= ? AND "time" < ? GROUP BY source, person
		) GROUP BY source`
	all := append([]any{on, on.Add(-(daysInWeek - 1) * day)}, args...)
	all = append(all, on.Add(-(daysInMonth-1)*day), on.Add(day))
	type row struct {
		source  string
		several SystemActive
	}
	rows, err := collect(ctx, w.db, query, all, func(rows *sql.Rows, each *row) error {
		return rows.Scan(&each.source, &each.several.DAU, &each.several.WAU, &each.several.MAU)
	})
	if err != nil {
		return fmt.Errorf("people on several systems: %w", err)
	}
	for _, each := range rows {
		of(into, each.source).Several = each.several
	}
	return nil
}

// DeviceShare is a kind of device's visitors in a range, and its active people on the range's last day. A person on
// two kinds is in both.
type DeviceShare struct {
	Device   string `json:"device"`
	Visitors int64  `json:"visitors"`
	DAU      int64  `json:"dau"`
	WAU      int64  `json:"wau"`
	MAU      int64  `json:"mau"`
}

// deviceOrder puts handhelds first, then computers, then the rest; an unknown device is last.
const deviceOrder = `coalesce(list_position(['phone', 'tablet', 'desktop', 'tv', 'other'], device), 99)`

// Devices splits the visitors of a range, and the people active on its last day, by the device they were on.
func (w *Warehouse) Devices(ctx context.Context, visits, active []string, r Range) ([]DeviceShare, error) {
	visitList, args := in(visits)
	activeList, activeArgs := in(active)
	week, month := r.To.Add(-(daysInWeek-1)*day), r.To.Add(-(daysInMonth-1)*day)
	earliest := r.From
	if month.Before(earliest) {
		earliest = month
	}
	args = append(slices.Clip(args), r.From)
	args = append(args, activeArgs...)
	args = append(args, month, earliest, r.end(), r.To, week)
	found, err := collect(ctx, w.db, `
		WITH seen AS (
		  SELECT person, coalesce(device, '') AS device, "time",
		    "name" IN `+visitList+` AND "time" >= ? AS visited, "name" IN `+activeList+` AND "time" >= ? AS active
		  FROM activity WHERE "time" >= ? AND "time" < ?
		)
		SELECT device, count(DISTINCT person) FILTER (visited),
		  count(DISTINCT person) FILTER (active AND "time" >= ?), count(DISTINCT person) FILTER (active AND "time" >= ?),
		  count(DISTINCT person) FILTER (active)
		FROM seen WHERE visited OR active GROUP BY device ORDER BY `+deviceOrder,
		args, func(rows *sql.Rows, each *DeviceShare) error {
			return rows.Scan(&each.Device, &each.Visitors, &each.DAU, &each.WAU, &each.MAU)
		})
	if err != nil {
		return nil, fmt.Errorf("devices: %w", err)
	}
	return found, nil
}

// Money is a sum in one currency, in its smallest unit.
type Money struct {
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
}

// EventCount is how often an event happened, and to how many people.
type EventCount struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Count  int64  `json:"count"`
	People int64  `json:"people"`
	Last   string `json:"last"`
}

// Events counts every event of a range.
func (w *Warehouse) Events(ctx context.Context, r Range) ([]EventCount, error) {
	found, err := collect(ctx, w.db, `
		SELECT "name", source, count(*), count(DISTINCT person), strftime(max("time"), '%Y-%m-%dT%H:%M:%SZ')
		FROM activity WHERE "time" >= ? AND "time" < ? GROUP BY ALL ORDER BY 3 DESC, 1, 2 LIMIT ?`,
		[]any{r.From, r.end(), maxRows}, func(rows *sql.Rows, each *EventCount) error {
			return rows.Scan(&each.Name, &each.Source, &each.Count, &each.People, &each.Last)
		})
	if err != nil {
		return nil, fmt.Errorf("event counts: %w", err)
	}
	return found, nil
}

// Totals is how many people did any of the events in a range.
func (w *Warehouse) Totals(ctx context.Context, events []string, r Range) (int64, error) {
	list, args := in(events)
	var people int64
	err := w.db.QueryRowContext(ctx,
		`SELECT count(DISTINCT person) FROM activity WHERE "name" IN `+list+` AND "time" >= ? AND "time" < ?`,
		append(args, r.From, r.end())...).Scan(&people)
	if err != nil {
		return 0, fmt.Errorf("people of events: %w", err)
	}
	return people, nil
}

// Daily is a day's count of people, and of each device. Someone on two devices is in both.
type Daily struct {
	Day     string           `json:"day"`
	People  int64            `json:"people"`
	Devices map[string]int64 `json:"devices"`
}

// DailyPeople counts the people who did any of the events, per day and per device.
func (w *Warehouse) DailyPeople(ctx context.Context, events []string, r Range) ([]Daily, error) {
	list, args := in(events)
	query := `
		SELECT strftime(c.day, '%Y-%m-%d'), count(DISTINCT a.person)
		FROM (SELECT unnest(range(?::DATE, ?::DATE, INTERVAL 1 DAY))::DATE AS day) AS c
		LEFT JOIN (SELECT person, "time"::DATE AS day FROM activity
		  WHERE "name" IN ` + list + ` AND "time" >= ? AND "time" < ?) AS a ON a.day = c.day
		GROUP BY c.day ORDER BY c.day`
	all := append([]any{r.From.Format(dateFormat), r.end().Format(dateFormat)}, args...)
	found, err := collect(ctx, w.db, query, append(all, r.From, r.end()), func(rows *sql.Rows, each *Daily) error {
		each.Devices = map[string]int64{}
		return rows.Scan(&each.Day, &each.People)
	})
	if err != nil {
		return nil, fmt.Errorf("daily people: %w", err)
	}
	type row struct {
		day, device string
		people      int64
	}
	devices, err := collect(ctx, w.db, `
		SELECT strftime("time"::DATE, '%Y-%m-%d'), coalesce(device, ''), count(DISTINCT person) FROM activity
		WHERE "name" IN `+list+` AND "time" >= ? AND "time" < ? GROUP BY ALL`,
		append(slices.Clip(args), r.From, r.end()), func(rows *sql.Rows, each *row) error {
			return rows.Scan(&each.day, &each.device, &each.people)
		})
	if err != nil {
		return nil, fmt.Errorf("daily people by device: %w", err)
	}
	at := map[string]int{}
	for i, each := range found {
		at[each.Day] = i
	}
	for _, each := range devices {
		found[at[each.day]].Devices[each.device] = each.people
	}
	return found, nil
}

// Revenue sums the events that carry an amount; refunds carry a negative one.
func (w *Warehouse) Revenue(ctx context.Context, r Range) ([]Money, error) {
	found, err := collect(ctx, w.db, `
		SELECT currency, sum(amount)::BIGINT FROM activity
		WHERE amount IS NOT NULL AND "time" >= ? AND "time" < ? GROUP BY currency ORDER BY 2 DESC, 1`,
		[]any{r.From, r.end()}, func(rows *sql.Rows, each *Money) error { return rows.Scan(&each.Currency, &each.Amount) })
	if err != nil {
		return nil, fmt.Errorf("revenue: %w", err)
	}
	return found, nil
}

// stepCondition is true for an event that counts as the step.
func stepCondition(step domain.Step) (string, []any) {
	list, args := in(step.Events)
	condition := `e."name" IN ` + list
	if len(step.Sources) > 0 {
		sources, sourceArgs := in(step.Sources)
		condition += " AND e.source IN " + sources
		args = append(args, sourceArgs...)
	}
	return condition, args
}

// Breakdown is what a funnel can be split by.
type Breakdown struct{ value string }

const (
	byNothing   = ""
	byChannel   = "channel"
	bySource    = "source"
	byCampaign  = "campaign"
	byReferrer  = "referrer"
	byLanding   = "landing"
	byCountry   = "country"
	byOS        = "os"
	byOSVersion = "os_version"
	byBrowser   = "browser"
	byDevice    = "device"
	byAppVer    = "app_version"
)

// NewBreakdownFromValue parses a submitted breakdown.
func NewBreakdownFromValue(value string) (Breakdown, error) {
	switch value {
	case byNothing, byChannel, bySource, byCampaign, byReferrer, byLanding, byCountry, byOS, byOSVersion, byBrowser,
		byDevice:
		return Breakdown{value}, nil
	default:
		return Breakdown{}, fmt.Errorf(
			"breakdown %q is not one of channel, source, campaign, referrer, landing, country, os, os_version, "+
				"browser, device", value)
	}
}

// BreakdownChannel splits by the kind of place people came from.
func BreakdownChannel() Breakdown { return Breakdown{byChannel} }

func (b Breakdown) String() string { return b.value }

// column is what the breakdown splits a person by: their first touch, the system they first had the app on, or the
// device they first came on.
func (b Breakdown) column() string {
	switch b.value {
	case byChannel:
		return "p.channel"
	case bySource:
		return "coalesce(p.utm_source, p.referrer)"
	case byCampaign:
		return "p.utm_campaign"
	case byReferrer:
		return "p.referrer"
	case byLanding:
		return "p.landing"
	case byCountry:
		return "p.country"
	case byOS, byOSVersion, byBrowser, byDevice:
		return "i.first"
	default:
		return "NULL"
	}
}

// firsts is what the breakdown needs of each person's earliest events, as i.first: the system they first had the app
// on, the browser they used, or the device they first came on.
func (b Breakdown) firsts() string {
	switch b.value {
	case byOS:
		return `SELECT person, arg_min(os, "time") AS first FROM activity
		  WHERE install IS NOT NULL AND os IS NOT NULL GROUP BY person`
	case byOSVersion:
		return `SELECT person, arg_min(CASE WHEN os_version IS NOT NULL THEN os || ' ' || os_version ELSE os END,
		  "time") AS first FROM activity WHERE install IS NOT NULL AND os IS NOT NULL GROUP BY person`
	case byBrowser:
		return `SELECT person, arg_min(browser, "time") AS first FROM activity WHERE browser IS NOT NULL GROUP BY person`
	case byDevice:
		return `SELECT person, arg_min(device, "time") AS first FROM activity WHERE device IS NOT NULL GROUP BY person`
	default:
		return `SELECT NULL::UUID AS person, NULL::VARCHAR AS first LIMIT 0`
	}
}

// FunnelStep is how many people got this far.
type FunnelStep struct {
	Label  string `json:"label"`
	People int64  `json:"people"`
	// Everyone is who did this step in the range at all, whether or not an earlier step is known.
	Everyone int64 `json:"everyone"`
	// MedianSeconds is how long the step took from the one before, among the people who took it with another event:
	// one event that is both steps took no time and says nothing about how long the step takes.
	MedianSeconds *float64 `json:"medianSeconds"`
}

// Funnel counts the people who entered in the range and how far they got within the funnel's window.
func (w *Warehouse) Funnel(ctx context.Context, funnel domain.Funnel, r Range) ([]FunnelStep, error) {
	with, args := funnelSteps(funnel, r)
	var parts []string
	for i, step := range funnel.Steps {
		condition, conditionArgs := stepCondition(step)
		waited := "NULL::DOUBLE"
		if i > 0 {
			waited = fmt.Sprintf("(SELECT median(epoch(reached - prior)) FROM s%d WHERE reached_id <> prior_id)", i)
		}
		parts = append(parts, fmt.Sprintf(`
			SELECT %d AS n, (SELECT count(*) FROM s%d),
			  (SELECT count(DISTINCT e.person) FROM activity AS e WHERE %s AND e."time" >= ? AND e."time" < ?), %s`,
			i, i, condition, waited))
		args = append(args, conditionArgs...)
		args = append(args, r.From, r.end())
	}
	n := 0
	found, err := collect(ctx, w.db, with+strings.Join(parts, " UNION ALL ")+" ORDER BY n", args,
		func(rows *sql.Rows, each *FunnelStep) error {
			var at int
			err := rows.Scan(&at, &each.People, &each.Everyone, &each.MedianSeconds)
			each.Label = funnel.Steps[n].Label
			n++
			return err
		})
	if err != nil {
		return nil, fmt.Errorf("funnel %q: %w", funnel.ID, err)
	}
	return found, nil
}

// funnelSteps is one CTE per step: who reached it, when and with which event, starting with their first entry in the
// range. Of events at the same moment the lowest ID reaches the step, so an event that is in two steps reaches both.
func funnelSteps(funnel domain.Funnel, r Range) (string, []any) {
	var ctes []string
	var args []any
	for i, step := range funnel.Steps {
		condition, conditionArgs := stepCondition(step)
		if i == 0 {
			ctes = append(ctes, `s0 AS MATERIALIZED (
				SELECT e.person, min(e."time") AS entered, min(e."time") AS reached, min(e."time") AS prior,
				  arg_min(e.id, (e."time", e.id)) AS reached_id, arg_min(e.id, (e."time", e.id)) AS prior_id
				FROM activity AS e WHERE `+condition+` AND e."time" >= ? AND e."time" < ? GROUP BY e.person)`)
			args = append(args, conditionArgs...)
			args = append(args, r.From, r.end())
			continue
		}
		ctes = append(ctes, fmt.Sprintf(`s%d AS MATERIALIZED (
			SELECT s.person, s.entered, min(e."time") AS reached, s.reached AS prior,
			  arg_min(e.id, (e."time", e.id)) AS reached_id, s.reached_id AS prior_id
			FROM s%d AS s JOIN activity AS e ON e.person = s.person
			WHERE %s AND e."time" >= s.reached AND e."time" < s.entered + to_days(?)
			GROUP BY s.person, s.entered, s.reached, s.reached_id)`, i, i-1, condition))
		args = append(args, conditionArgs...)
		args = append(args, funnel.WindowDays)
	}
	return "WITH " + strings.Join(ctes, ",\n"), args
}

// AttributionRow is one origin: how far its people got, what they paid, and the links they came by.
type AttributionRow struct {
	Origin  string  `json:"origin"`
	People  []int64 `json:"people"`
	Revenue []Money `json:"revenue"`
	// Links are the ones that brought the most people, so they can add up to fewer than the origin has.
	Links []AttributionLink `json:"links"`
}

// AttributionLink is one way people first came: the site the link was on, and the labels it carried.
type AttributionLink struct {
	Touch

	People  []int64 `json:"people"`
	Revenue []Money `json:"revenue"`
}

// linkColumns are what tells one link from another, in the order fields lists them.
const linkColumns = "channel, referrer, source, medium, campaign, term, content"

func (t *Touch) fields() []any {
	return []any{&t.Channel, &t.Referrer, &t.Source, &t.Medium, &t.Campaign, &t.Term, &t.Content}
}

// Attribution splits a funnel by where its people first came from, and each origin by link.
//
// Revenue is all that these people ever paid, so a range's origins keep growing as their people renew.
func (w *Warehouse) Attribution(
	ctx context.Context, funnel domain.Funnel, by Breakdown, r Range,
) ([]AttributionRow, error) {
	with, args := funnelSteps(funnel, r)
	// A labeled link in an email is the same link whichever mail app it was opened in.
	with += `, i AS (` + by.firsts() + `), came AS (
		SELECT s0.person, coalesce(` + by.column() + `, '') AS origin, coalesce(p.channel, '') AS channel,
		  CASE WHEN p.channel = 'email' AND p.utm_source IS NOT NULL THEN '' ELSE coalesce(p.referrer, '') END AS referrer,
		  coalesce(p.utm_source, '') AS source, coalesce(p.utm_medium, '') AS medium,
		  coalesce(p.utm_campaign, '') AS campaign, coalesce(p.utm_term, '') AS term,
		  coalesce(p.utm_content, '') AS content
		FROM s0 LEFT JOIN people AS p ON p.id = s0.person LEFT JOIN i ON i.person = s0.person)`
	columns, joins := make([]string, len(funnel.Steps)), make([]string, len(funnel.Steps))
	for i := range funnel.Steps {
		columns[i] = fmt.Sprintf("count(s%d.person)", i)
		joins[i] = fmt.Sprintf("LEFT JOIN s%d ON s%d.person = came.person", i, i)
	}
	counts, from := strings.Join(columns, ", "), " FROM came "+strings.Join(joins, " ")
	found, err := collect(ctx, w.db, with+`
		SELECT origin, `+counts+from+` GROUP BY origin ORDER BY 2 DESC, 1 LIMIT ?`,
		append(slices.Clip(args), maxRows), func(rows *sql.Rows, each *AttributionRow) error {
			each.People, each.Revenue, each.Links = make([]int64, len(funnel.Steps)), []Money{}, []AttributionLink{}
			return rows.Scan(append([]any{&each.Origin}, pointers(each.People)...)...)
		})
	if err != nil {
		return nil, fmt.Errorf("attribution: %w", err)
	}
	at := map[string]*AttributionRow{}
	for i := range found {
		at[found[i].Origin] = &found[i]
	}
	type row struct {
		origin string
		link   AttributionLink
	}
	links, err := collect(ctx, w.db, with+`
		SELECT origin, `+linkColumns+`, `+counts+from+` GROUP BY origin, `+linkColumns+`
		QUALIFY row_number() OVER (PARTITION BY origin ORDER BY count(s0.person) DESC, `+linkColumns+`) <= ?
		ORDER BY count(s0.person) DESC, `+linkColumns,
		append(slices.Clip(args), maxLinks), func(rows *sql.Rows, each *row) error {
			each.link.People, each.link.Revenue = make([]int64, len(funnel.Steps)), []Money{}
			into := append([]any{&each.origin}, each.link.fields()...)
			return rows.Scan(append(into, pointers(each.link.People)...)...)
		})
	if err != nil {
		return nil, fmt.Errorf("attribution links: %w", err)
	}
	for _, each := range links {
		if origin, ok := at[each.origin]; ok {
			origin.Links = append(origin.Links, each.link)
		}
	}
	return found, w.addRevenue(ctx, with, args, at)
}

func pointers(values []int64) []any {
	all := make([]any, len(values))
	for i := range values {
		all[i] = &values[i]
	}
	return all
}

// addRevenue gives each origin, and each of its links, what their people paid.
func (w *Warehouse) addRevenue(ctx context.Context, with string, args []any, into map[string]*AttributionRow) error {
	type paid struct {
		origin string
		whole  bool
		touch  Touch
		money  Money
	}
	found, err := collect(ctx, w.db, with+`
		SELECT origin, grouping(channel) = 1, coalesce(channel, ''), coalesce(referrer, ''), coalesce(source, ''),
		  coalesce(medium, ''), coalesce(campaign, ''), coalesce(term, ''), coalesce(content, ''),
		  currency, sum(amount)::BIGINT
		FROM (SELECT came.*, a.currency, a.amount FROM came JOIN activity AS a ON a.person = came.person
		  WHERE a.amount IS NOT NULL)
		GROUP BY GROUPING SETS ((origin, currency), (origin, `+linkColumns+`, currency)) ORDER BY 11 DESC, 10`, args,
		func(rows *sql.Rows, each *paid) error {
			fields := append([]any{&each.origin, &each.whole}, each.touch.fields()...)
			return rows.Scan(append(fields, &each.money.Currency, &each.money.Amount)...)
		})
	if err != nil {
		return fmt.Errorf("attribution revenue: %w", err)
	}
	for _, each := range found {
		origin, ok := into[each.origin]
		if !ok {
			continue
		}
		if each.whole {
			origin.Revenue = append(origin.Revenue, each.money)
			continue
		}
		for i := range origin.Links {
			if link := &origin.Links[i]; link.Touch == each.touch {
				link.Revenue = append(link.Revenue, each.money)
			}
		}
	}
	return nil
}

// Cohort is the people first active in one week, and how many came back in each week since.
type Cohort struct {
	Week   string  `json:"week"`
	People int64   `json:"people"`
	Weeks  []int64 `json:"weeks"`
}

// Retention follows people from the week they were first active.
func (w *Warehouse) Retention(ctx context.Context, events []string, weeks int) ([]Cohort, error) {
	list, args := in(events)
	type cell struct {
		week   string
		offset int
		people int64
	}
	found, err := collect(ctx, w.db, `
		WITH active AS (
		  SELECT DISTINCT person, date_trunc('week', "time")::DATE AS week FROM activity WHERE "name" IN `+list+`
		),
		cohorts AS (SELECT person, min(week) AS week FROM active GROUP BY person)
		SELECT strftime(c.week, '%Y-%m-%d'), ((a.week - c.week) // 7)::INTEGER, count(*)
		FROM cohorts AS c JOIN active AS a ON a.person = c.person
		WHERE c.week >= date_trunc('week', ?::DATE)::DATE - ?::INTEGER
		GROUP BY ALL ORDER BY 1, 2`,
		append(args, time.Now().UTC().Format(dateFormat), (weeks-1)*daysInWeek),
		func(rows *sql.Rows, each *cell) error { return rows.Scan(&each.week, &each.offset, &each.people) })
	if err != nil {
		return nil, fmt.Errorf("retention: %w", err)
	}
	cohorts := []Cohort{}
	for _, each := range found {
		if len(cohorts) == 0 || cohorts[len(cohorts)-1].Week != each.week {
			started, parseErr := time.Parse(dateFormat, each.week)
			if parseErr != nil {
				return nil, fmt.Errorf("cohort week %q: %w", each.week, parseErr)
			}
			length := int(time.Since(started)/(daysInWeek*day)) + 1
			cohorts = append(cohorts, Cohort{Week: each.week, Weeks: make([]int64, max(length, 1))})
		}
		cohort := &cohorts[len(cohorts)-1]
		if each.offset == 0 {
			cohort.People = each.people
		}
		if each.offset < len(cohort.Weeks) {
			cohort.Weeks[each.offset] = each.people
		}
	}
	return cohorts, nil
}

func collect[T any](
	ctx context.Context, db *sql.DB, query string, args []any, scan func(rows *sql.Rows, each *T) error,
) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := []T{}
	for rows.Next() {
		var each T
		if err := scan(rows, &each); err != nil {
			return nil, err
		}
		found = append(found, each)
	}
	return found, rows.Err()
}
