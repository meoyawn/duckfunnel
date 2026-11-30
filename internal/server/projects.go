package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

func nowUTC() time.Time { return time.Now().UTC() }

func (s *Server) routeProjects(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/projects", s.handle(s.newProject))
	mux.HandleFunc("PUT /api/projects/{project}", s.handle(s.renameProject))
	mux.HandleFunc("GET /api/projects/{project}/logo", s.readLogo)
	mux.HandleFunc("PUT /api/projects/{project}/logo", s.handle(s.saveLogo))
	mux.HandleFunc("DELETE /api/projects/{project}/logo", s.handle(s.removeLogo))
	mux.HandleFunc("GET /api/projects/{project}/config", s.handle(s.readConfig))
	mux.HandleFunc("PUT /api/projects/{project}/config", s.handle(s.saveConfig))
	mux.HandleFunc("GET /api/projects/{project}/people/{person}", s.handle(s.readPerson))
	mux.HandleFunc("POST /api/projects/{project}/people/find", s.handle(s.findPerson))
	mux.HandleFunc("POST /api/projects/{project}/people/{person}/hide", s.handle(s.hidePerson))
}

type newProjectRequest struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (s *Server) newProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	body, err := decode[newProjectRequest](r)
	if err != nil {
		return nil, err
	}
	if err := s.ownsSomething(r.Context(), user.ID); err != nil {
		return nil, err
	}
	project, err := s.control.NewProject(r.Context(), body.Slug, body.Name, user.ID)
	if errors.Is(err, control.ErrTaken) {
		return nil, err
	}
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	if _, err := s.warehouse(r.Context(), project.ID); err != nil {
		return nil, err
	}
	return newProjectAnswer(*project, domain.RoleOwner()), nil
}

// ownsSomething keeps guests from filling the server with projects.
func (s *Server) ownsSomething(ctx context.Context, userID string) error {
	memberships, err := s.control.Memberships(ctx, userID)
	if err != nil {
		return err
	}
	for _, each := range memberships {
		if each.Role == domain.RoleOwner() {
			return nil
		}
	}
	return refuse(http.StatusForbidden, "only someone who owns a project may add another")
}

type renameRequest struct {
	Name string `json:"name"`
}

func (s *Server) renameProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[renameRequest](r)
	if err != nil {
		return nil, err
	}
	err = s.control.Rename(r.Context(), membership.Project.ID, body.Name)
	if err != nil && !errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	return done{}, err
}

// readLogo answers with the image itself, which nothing but an <img> has a use for.
func (s *Server) readLogo(w http.ResponseWriter, r *http.Request) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		s.answerError(w, r, err)
		return
	}
	svg, err := s.control.Logo(r.Context(), membership.Project.ID)
	if err != nil {
		s.answerError(w, r, err)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "image/svg+xml")
	// Opened as a page of its own, it still runs nothing and loads nothing.
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Cache-Control", "private, no-cache")
	header.Set("ETag", `"`+membership.Project.Logo+`"`)
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(svg))
}

type logoRequest struct {
	SVG string `json:"svg"`
}

func (s *Server) saveLogo(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[logoRequest](r)
	if err != nil {
		return nil, err
	}
	logo, err := domain.NewLogoFromValue(body.SVG)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	return done{}, s.control.SaveLogo(r.Context(), membership.Project.ID, logo)
}

func (s *Server) removeLogo(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	return done{}, s.control.RemoveLogo(r.Context(), membership.Project.ID)
}

func (s *Server) readConfig(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, err
	}
	return membership.Project.Config, nil
}

func (s *Server) saveConfig(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	config, err := decode[domain.Config](r)
	if err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	return done{}, s.control.SaveConfig(r.Context(), membership.Project.ID, config)
}

// viewing is a project's events, for someone who may read them.
func (s *Server) viewing(r *http.Request) (*control.Membership, *warehouse.Warehouse, error) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, nil, err
	}
	open, err := s.warehouse(r.Context(), membership.Project.ID)
	return membership, open, err
}

func (s *Server) readPerson(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(r.PathValue("person"))
	if err != nil {
		return nil, refuse(http.StatusNotFound, "there is no such person")
	}
	person, err := open.Person(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, refuse(http.StatusNotFound, "there is no such person")
	}
	return person, nil
}

type findPersonRequest struct {
	Query string `json:"query"`
}

type foundPerson struct {
	Person string `json:"person"`
}

// findPerson looks up an email address, which is only compared by its hash, or an account, install or visitor ID.
func (s *Server) findPerson(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	body, err := decode[findPersonRequest](r)
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(body.Query)
	aliases := []warehouse.Alias{
		{Kind: domain.AliasAccount(), Value: query},
		{Kind: domain.AliasInstall(), Value: query},
		{Kind: domain.AliasVisitor(), Value: query},
	}
	if strings.Contains(query, "@") {
		aliases = []warehouse.Alias{{Kind: domain.AliasEmail(), Value: membership.Project.HashEmail(query)}}
	}
	for _, alias := range aliases {
		id, err := open.FindPerson(r.Context(), alias)
		if err != nil {
			return nil, err
		}
		if id != nil {
			return foundPerson{id.String()}, nil
		}
	}
	return nil, refuse(http.StatusNotFound, "nobody has this email or ID")
}

type hidePersonRequest struct {
	Hidden bool `json:"hidden"`
}

func (s *Server) hidePerson(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[hidePersonRequest](r)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(r.PathValue("person"))
	if err != nil {
		return nil, refuse(http.StatusNotFound, "there is no such person")
	}
	open, err := s.warehouse(r.Context(), membership.Project.ID)
	if err != nil {
		return nil, err
	}
	return done{}, open.Hide(r.Context(), id, body.Hidden)
}
