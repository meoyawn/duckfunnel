package server

import (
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
	mux.HandleFunc("PUT /api/project", s.handle(s.renameProject))
	mux.HandleFunc("GET /api/logo", s.readLogo)
	mux.HandleFunc("PUT /api/logo", s.handle(s.saveLogo))
	mux.HandleFunc("DELETE /api/logo", s.handle(s.removeLogo))
	mux.HandleFunc("GET /api/config", s.handle(s.readConfig))
	mux.HandleFunc("PUT /api/config", s.handle(s.saveConfig))
	mux.HandleFunc("GET /api/people/{person}", s.handle(s.readPerson))
	mux.HandleFunc("POST /api/people/find", s.handle(s.findPerson))
	mux.HandleFunc("POST /api/people/{person}/hide", s.handle(s.hidePerson))
}

type renameRequest struct {
	Name string `json:"name"`
}

func (s *Server) renameProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
		return nil, err
	}
	body, err := decode[renameRequest](r)
	if err != nil {
		return nil, err
	}
	err = s.control.Rename(r.Context(), body.Name)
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
	svg, err := s.control.Logo(r.Context())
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
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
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
	return done{}, s.control.SaveLogo(r.Context(), logo)
}

func (s *Server) removeLogo(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
		return nil, err
	}
	return done{}, s.control.RemoveLogo(r.Context())
}

func (s *Server) readConfig(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, err
	}
	return membership.Project.Config, nil
}

func (s *Server) saveConfig(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
		return nil, err
	}
	config, err := decode[domain.Config](r)
	if err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	return done{}, s.control.SaveConfig(r.Context(), config)
}

// viewing is the project and its events, for someone who may read them.
func (s *Server) viewing(r *http.Request) (*control.Membership, *warehouse.Warehouse, error) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, nil, err
	}
	return membership, s.warehouse, nil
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
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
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
	return done{}, s.warehouse.Hide(r.Context(), id, body.Hidden)
}
