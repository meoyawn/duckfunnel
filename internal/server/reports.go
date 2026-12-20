package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
	"golang.org/x/sync/errgroup"
)

const (
	defaultDays  = 30
	defaultWeeks = 12
	maxWeeks     = 52
	recentEvents = 100
	dateLayout   = "2006-01-02"
	// maxMinVisitors is the most people at the first step a rate may be asked to need.
	maxMinVisitors = 1_000_000_000
)

func (s *Server) routeReports(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/overview", s.handle(s.readOverview))
	mux.HandleFunc("GET /api/online", s.handle(s.readOnline))
	mux.HandleFunc("GET /api/funnel", s.handle(s.readFunnel))
	mux.HandleFunc("GET /api/attribution", s.handle(s.readAttribution))
	mux.HandleFunc("GET /api/pages", s.handle(s.readPages))
	mux.HandleFunc("GET /api/active", s.handle(s.readActive))
	mux.HandleFunc("GET /api/retention", s.handle(s.readRetention))
	// Not /api/events: on a host named analytics, ad blockers refuse any path with /event in it.
	mux.HandleFunc("GET /api/names", s.handle(s.readEvents))
	mux.HandleFunc("GET /api/recent", s.handle(s.readRecent))
}

// requestRange is the range a request asks for; the last 30 days when it does not say.
func requestRange(r *http.Request) (warehouse.Range, error) {
	return namedRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
}

func namedRange(from, to string) (warehouse.Range, error) {
	if from == "" && to == "" {
		return warehouse.LastDays(defaultDays), nil
	}
	found, err := warehouse.NewRange(from, to)
	if err != nil {
		return found, refuse(http.StatusBadRequest, "%v", err)
	}
	return found, nil
}

func weeks(text string) (int, error) {
	if text == "" {
		return defaultWeeks, nil
	}
	count, err := strconv.Atoi(text)
	if err != nil || count < 1 || count > maxWeeks {
		return 0, refuse(http.StatusBadRequest, "weeks %q must be 1 to %d", cut(text, maxName), maxWeeks)
	}
	return count, nil
}

type count struct {
	Now    int64 `json:"now"`
	Before int64 `json:"before"`
}

type overview struct {
	From     string                   `json:"from"`
	To       string                   `json:"to"`
	Visitors count                    `json:"visitors"`
	Daily    []warehouse.Daily        `json:"dailyVisitors"`
	Active   *warehouse.ActiveDay     `json:"active"`
	Before   *warehouse.ActiveDay     `json:"activeBefore"`
	Surfaces []warehouse.SourceActive `json:"surfaces"`
	Devices  []warehouse.DeviceShare  `json:"devices"`
	Browsers []warehouse.BrowserShare `json:"browsers"`
	Revenue  []warehouse.Money        `json:"revenue"`
	Earlier  []warehouse.Money        `json:"revenueBefore"`
	Funnel   *funnelReport            `json:"funnel"`
}

type funnelReport struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	WindowDays int                    `json:"windowDays"`
	AnyOrder   bool                   `json:"anyOrder"`
	Steps      []warehouse.FunnelStep `json:"steps"`
}

func makeOverview(
	ctx context.Context, project *control.Project, open *warehouse.Warehouse, r warehouse.Range,
) (*overview, error) {
	answer := &overview{From: r.From.Format(dateLayout), To: r.To.Format(dateLayout)}
	config, before := project.Config, r.Previous()
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		answer.Visitors.Now, err = open.Totals(ctx, config.VisitEvents, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Visitors.Before, err = open.Totals(ctx, config.VisitEvents, before)
		return err
	})
	group.Go(func() (err error) {
		answer.Daily, err = open.DailyPeople(ctx, config.VisitEvents, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Active, err = activeOn(ctx, open, config, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Before, err = activeOn(ctx, open, config, before)
		return err
	})
	group.Go(func() (err error) {
		answer.Surfaces, err = open.ActiveBySource(ctx, config.ActiveEvents, r.To)
		return err
	})
	group.Go(func() (err error) {
		answer.Devices, err = open.Devices(ctx, config.VisitEvents, config.ActiveEvents, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Browsers, err = open.Browsers(ctx, config.VisitEvents, config.ActiveEvents, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Revenue, err = open.Revenue(ctx, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Earlier, err = open.Revenue(ctx, before)
		return err
	})
	group.Go(func() (err error) {
		if len(config.Funnels) > 0 {
			answer.Funnel, err = makeFunnel(ctx, open, config.Funnels[0], r)
		}
		return err
	})
	return answer, group.Wait()
}

// activeOn is the last day of a range.
func activeOn(
	ctx context.Context, open *warehouse.Warehouse, config domain.Config, r warehouse.Range,
) (*warehouse.ActiveDay, error) {
	days, err := open.Active(ctx, config.ActiveEvents, warehouse.Surface{}, warehouse.Split{},
		warehouse.Range{From: r.To, To: r.To})
	if err != nil || len(days) == 0 || len(days[0].Days) == 0 {
		return nil, err
	}
	return &days[0].Days[0], nil
}

func makeFunnel(
	ctx context.Context, open *warehouse.Warehouse, funnel domain.Funnel, r warehouse.Range,
) (*funnelReport, error) {
	steps, err := open.Funnel(ctx, funnel, r)
	if err != nil {
		return nil, err
	}
	return &funnelReport{funnel.ID, funnel.Name, funnel.WindowDays, funnel.AnyOrder, steps}, nil
}

func (s *Server) readOverview(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	asked, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	return makeOverview(r.Context(), &membership.Project, open, asked)
}

func (s *Server) readFunnel(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	asked, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	funnel, err := membership.Project.Config.Funnel(r.URL.Query().Get("funnel"))
	if err != nil {
		return nil, refuse(http.StatusNotFound, "%v", err)
	}
	return makeFunnel(r.Context(), open, funnel, asked)
}

// tableAsk is what a table of a funnel is asked for: which funnel, ranked how, and from how few people at the first
// step a rate ranks with the rest.
type tableAsk struct {
	funnel, sort string
	minVisitors  int64
}

func askedTable(query url.Values) (tableAsk, error) {
	least, err := minVisitors(query.Get("min_visitors"))
	return tableAsk{query.Get("funnel"), query.Get("sort"), least}, err
}

// minVisitors is the fewest people at the first step a rate ranks with the rest: 20 unless asked.
func minVisitors(text string) (int64, error) {
	if text == "" {
		return warehouse.DefaultMinVisitors, nil
	}
	count, err := strconv.ParseInt(text, 10, 64)
	if err != nil || count < 0 || count > maxMinVisitors {
		return 0, refuse(http.StatusBadRequest, "min_visitors %q must be 0 to %d", cut(text, maxName), maxMinVisitors)
	}
	return count, nil
}

// table is the funnel asked for, and the order its rows are ranked in.
func (a tableAsk) table(project *control.Project) (domain.Funnel, warehouse.Order, error) {
	funnel, err := project.Config.Funnel(a.funnel)
	if err != nil {
		return funnel, warehouse.Order{}, refuse(http.StatusNotFound, "%v", err)
	}
	order, err := warehouse.NewOrder(a.sort, a.minVisitors)
	if err == nil {
		err = order.Fits(len(funnel.Steps))
	}
	if err != nil {
		return funnel, order, refuse(http.StatusBadRequest, "%v", err)
	}
	return funnel, order, nil
}

func labels(funnel domain.Funnel) []string {
	all := make([]string, len(funnel.Steps))
	for i, step := range funnel.Steps {
		all[i] = step.Label
	}
	return all
}

type attributionReport struct {
	Funnel string `json:"funnel"`
	By     string `json:"by"`
	// Sort is what ranks the rows, and the links in each, the most first: the one asked for, else revenue when the
	// range has any, else people. The unknown row is always last.
	Sort string `json:"sort"`
	// MinVisitors is the fewest people at the first step a rate ranks with the rest: ranked by a rate, rows with
	// fewer go below them, marked small.
	MinVisitors int64                      `json:"minVisitors"`
	Steps       []string                   `json:"steps"`
	Rows        []warehouse.AttributionRow `json:"rows"`
}

func makeAttribution(
	ctx context.Context, project *control.Project, open *warehouse.Warehouse, by string, asked tableAsk,
	r warehouse.Range,
) (*attributionReport, error) {
	funnel, order, err := asked.table(project)
	if err != nil {
		return nil, err
	}
	breakdown, err := warehouse.NewBreakdownFromValue(by)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	if by == "" {
		breakdown = warehouse.BreakdownChannel()
	}
	rows, order, err := open.Attribution(ctx, funnel, breakdown, order, r)
	if err != nil {
		return nil, err
	}
	return &attributionReport{
		Funnel: funnel.ID, By: breakdown.String(), Sort: order.String(), MinVisitors: order.MinVisitors(),
		Steps: labels(funnel), Rows: rows,
	}, nil
}

func (s *Server) readAttribution(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	days, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	asked, err := askedTable(r.URL.Query())
	if err != nil {
		return nil, err
	}
	return makeAttribution(r.Context(), &membership.Project, open, r.URL.Query().Get("by"), asked, days)
}

// pagesReport is every page people viewed before going on through the funnel, not only the first: the people overlap,
// while the revenue, credited to the pages each payer viewed before paying, adds up to the range's.
type pagesReport struct {
	Funnel string `json:"funnel"`
	// Credit is which of the pages a payer viewed before first paying get what they paid: split, last or first.
	Credit      string              `json:"credit"`
	Sort        string              `json:"sort"`
	MinVisitors int64               `json:"minVisitors"`
	Steps       []string            `json:"steps"`
	Rows        []warehouse.PageRow `json:"rows"`
	// All is everyone the rows count, each once.
	All warehouse.PageRow `json:"all"`
}

func makePages(
	ctx context.Context, project *control.Project, open *warehouse.Warehouse, credit string, asked tableAsk,
	r warehouse.Range,
) (*pagesReport, error) {
	funnel, order, err := asked.table(project)
	if err != nil {
		return nil, err
	}
	credited, err := warehouse.NewCredit(credit)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	rows, all, order, err := open.Pages(ctx, funnel, credited, order, r)
	if err != nil {
		return nil, err
	}
	return &pagesReport{
		Funnel: funnel.ID, Credit: credited.String(), Sort: order.String(), MinVisitors: order.MinVisitors(),
		Steps: labels(funnel), Rows: rows, All: all,
	}, nil
}

func (s *Server) readPages(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	days, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	asked, err := askedTable(r.URL.Query())
	if err != nil {
		return nil, err
	}
	return makePages(r.Context(), &membership.Project, open, r.URL.Query().Get("credit"), asked, days)
}

type activeReport struct {
	Events []string               `json:"events"`
	Parts  []warehouse.ActivePart `json:"parts"`
	// Everyone is the last day of the range, whatever the report is narrowed to.
	Everyone *warehouse.ActiveDay     `json:"everyone"`
	Surfaces []warehouse.SourceActive `json:"surfaces"`
	Cohorts  warehouse.InstallCohorts `json:"cohorts"`
}

func makeActive(
	ctx context.Context, project *control.Project, open *warehouse.Warehouse,
	on warehouse.Surface, by string, r warehouse.Range,
) (*activeReport, error) {
	split, err := warehouse.NewSplitFromValue(by)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	answer := &activeReport{Events: project.Config.ActiveEvents}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		answer.Parts, err = open.Active(ctx, answer.Events, on, split, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Everyone, err = activeOn(ctx, open, project.Config, r)
		return err
	})
	group.Go(func() (err error) {
		answer.Surfaces, err = open.ActiveBySource(ctx, answer.Events, r.To)
		return err
	})
	group.Go(func() (err error) {
		answer.Cohorts, err = open.InstallCohorts(ctx, on, r)
		return err
	})
	return answer, group.Wait()
}

func (s *Server) readActive(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	asked, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	query := r.URL.Query()
	on := warehouse.Surface{
		Source: query.Get("source"), OS: query.Get("os"), OSVersion: query.Get("os_version"),
		Browser: query.Get("browser"), Device: query.Get("device"),
	}
	return makeActive(r.Context(), &membership.Project, open, on, query.Get("split"), asked)
}

func (s *Server) readRetention(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	asked, err := weeks(r.URL.Query().Get("weeks"))
	if err != nil {
		return nil, err
	}
	return open.Retention(r.Context(), membership.Project.Config.ActiveEvents, asked)
}

func (s *Server) readEvents(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	asked, err := requestRange(r)
	if err != nil {
		return nil, err
	}
	return open.Events(r.Context(), asked)
}

func (s *Server) readRecent(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	return open.Recent(r.Context(), recentEvents)
}
