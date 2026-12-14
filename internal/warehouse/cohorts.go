package warehouse

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// BrowserShare is a browser's visitors in a range, and its active people on the range's last day. A person on two
// browsers is in both.
type BrowserShare struct {
	Browser  string `json:"browser"`
	Visitors int64  `json:"visitors"`
	DAU      int64  `json:"dau"`
	WAU      int64  `json:"wau"`
	MAU      int64  `json:"mau"`
}

// Browsers splits the visitors of a range, and the people active on its last day, by the browser they used.
func (w *Warehouse) Browsers(ctx context.Context, visits, active []string, r Range) ([]BrowserShare, error) {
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
		  SELECT person, browser, "time",
		    "name" IN `+visitList+` AND "time" >= ? AS visited, "name" IN `+activeList+` AND "time" >= ? AS active
		  FROM activity WHERE browser IS NOT NULL AND "time" >= ? AND "time" < ?
		)
		SELECT browser, count(DISTINCT person) FILTER (visited),
		  count(DISTINCT person) FILTER (active AND "time" >= ?), count(DISTINCT person) FILTER (active AND "time" >= ?),
		  count(DISTINCT person) FILTER (active)
		FROM seen WHERE visited OR active GROUP BY browser ORDER BY 2 DESC, 5 DESC, 1`,
		args, func(rows *sql.Rows, each *BrowserShare) error {
			return rows.Scan(&each.Browser, &each.Visitors, &each.DAU, &each.WAU, &each.MAU)
		})
	if err != nil {
		return nil, fmt.Errorf("browsers: %w", err)
	}
	return found, nil
}

// ReleaseCohort is one OS version's active installs split by their latest app version.
type ReleaseCohort struct {
	OSVersion string           `json:"osVersion"`
	Installs  int64            `json:"installs"`
	Versions  map[string]int64 `json:"versions"`
}

// OSCohort is one operating system's active installs split by OS version and latest app version.
type OSCohort struct {
	OS       string           `json:"os"`
	Installs int64            `json:"installs"`
	Versions map[string]int64 `json:"versions"`
	Releases []ReleaseCohort  `json:"releases,omitempty"`
}

// InstallCohorts is active installs across OS releases and their latest app versions in a range.
type InstallCohorts struct {
	AppVersions []string   `json:"appVersions"`
	Systems     []OSCohort `json:"systems"`
}

type cohortRow struct {
	os, osVersion, appVersion string
	installs                  int64
}

// InstallCohorts counts each active install once by its latest OS, OS version and app version in the range.
func (w *Warehouse) InstallCohorts(ctx context.Context, on Surface, r Range) (InstallCohorts, error) {
	args := []any{
		r.From, r.end(), on.Source, on.Source,
		on.OS, on.OS, on.OSVersion, on.OSVersion, on.Device, on.Device, on.Browser, on.Browser,
	}
	rows, err := collect(ctx, w.db, `
		WITH latest AS (
		  SELECT
		    coalesce(arg_max(os, ("time", received)) FILTER (WHERE os IS NOT NULL), '') AS os,
		    coalesce(arg_max(os_version, ("time", received)) FILTER (WHERE os_version IS NOT NULL), '') AS os_version,
		    coalesce(arg_max(app_version, ("time", received)) FILTER (WHERE app_version IS NOT NULL), '') AS app_version,
		    coalesce(arg_max(device, ("time", received)) FILTER (WHERE device IS NOT NULL), '') AS device,
		    coalesce(arg_max(browser, ("time", received)) FILTER (WHERE browser IS NOT NULL), '') AS browser
		  FROM activity
		  WHERE install IS NOT NULL AND "time" >= ? AND "time" < ? AND (? = '' OR source = ?)
		  GROUP BY source, install
		)
		SELECT os, os_version, app_version, count(*)::BIGINT
		FROM latest
		WHERE app_version <> ''
		  AND (? = '' OR os = ?)
		  AND (? = '' OR os_version = ?)
		  AND (? = '' OR device = ?)
		  AND (? = '' OR browser = ?)
		GROUP BY os, os_version, app_version`,
		args, func(rows *sql.Rows, each *cohortRow) error {
			return rows.Scan(&each.os, &each.osVersion, &each.appVersion, &each.installs)
		})
	if err != nil {
		return InstallCohorts{}, fmt.Errorf("install cohorts: %w", err)
	}
	return buildCohorts(rows), nil
}

func buildCohorts(rows []cohortRow) InstallCohorts {
	appVersions := map[string]bool{}
	systems := map[string]*OSCohort{}
	releases := map[string]map[string]*ReleaseCohort{}
	for _, each := range rows {
		appVersions[each.appVersion] = true
		sys := ensureSystem(systems, releases, each.os)
		sys.Installs += each.installs
		sys.Versions[each.appVersion] += each.installs
		rel := ensureRelease(releases[each.os], each.osVersion)
		rel.Installs += each.installs
		rel.Versions[each.appVersion] += each.installs
	}
	versions := slices.Collect(maps.Keys(appVersions))
	slices.SortFunc(versions, compareVersionDesc)
	answer := InstallCohorts{
		AppVersions: versions,
		Systems:     make([]OSCohort, 0, len(systems)),
	}
	for osName, sys := range systems {
		sys.Releases = sortReleases(releases[osName])
		answer.Systems = append(answer.Systems, *sys)
	}
	slices.SortFunc(answer.Systems, func(a, b OSCohort) int {
		return cmp.Or(cmp.Compare(b.Installs, a.Installs), strings.Compare(a.OS, b.OS))
	})
	return answer
}

func ensureSystem(
	systems map[string]*OSCohort, releases map[string]map[string]*ReleaseCohort, osName string,
) *OSCohort {
	sys, ok := systems[osName]
	if !ok {
		sys = &OSCohort{OS: osName, Versions: map[string]int64{}}
		systems[osName] = sys
		releases[osName] = map[string]*ReleaseCohort{}
	}
	return sys
}

func ensureRelease(byVersion map[string]*ReleaseCohort, osVersion string) *ReleaseCohort {
	rel, ok := byVersion[osVersion]
	if !ok {
		rel = &ReleaseCohort{OSVersion: osVersion, Versions: map[string]int64{}}
		byVersion[osVersion] = rel
	}
	return rel
}

func sortReleases(byVersion map[string]*ReleaseCohort) []ReleaseCohort {
	hasKnown := false
	for version := range byVersion {
		if version != "" {
			hasKnown = true
			break
		}
	}
	if !hasKnown {
		return nil
	}
	out := make([]ReleaseCohort, 0, len(byVersion))
	for _, rel := range byVersion {
		out = append(out, *rel)
	}
	slices.SortFunc(out, func(a, b ReleaseCohort) int {
		return compareReleaseDesc(a.OSVersion, b.OSVersion, a.Installs, b.Installs)
	})
	return out
}

func compareReleaseDesc(a, b string, installsA, installsB int64) int {
	if a == "" || b == "" {
		if a == b {
			return 0
		}
		if a == "" {
			return 1
		}
		return -1
	}
	if hasNumericPrefix(a) && hasNumericPrefix(b) {
		return compareVersionDesc(a, b)
	}
	return cmp.Or(cmp.Compare(installsB, installsA), strings.Compare(a, b))
}

func compareVersionDesc(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := range max(len(pa), len(pb)) {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va != vb {
			return cmp.Compare(vb, va)
		}
	}
	return strings.Compare(b, a)
}

func hasNumericPrefix(text string) bool {
	return text != "" && text[0] >= '0' && text[0] <= '9'
}

func versionParts(text string) []int {
	core, _, _ := strings.Cut(text, "-")
	core = strings.ReplaceAll(core, "+", ".")
	parts := strings.Split(core, ".")
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return numbers
		}
		numbers = append(numbers, n)
	}
	return numbers
}
