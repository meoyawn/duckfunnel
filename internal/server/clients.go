package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

func (s *Server) routeClients(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{project}/clients", s.handle(s.readClients))
	mux.HandleFunc("POST /api/projects/{project}/clients", s.handle(s.newClient))
	mux.HandleFunc("PUT /api/projects/{project}/clients/{client}", s.handle(s.saveClient))
	mux.HandleFunc("POST /api/projects/{project}/clients/{client}/rotate", s.handle(s.rotateClient))
	mux.HandleFunc("DELETE /api/projects/{project}/clients/{client}", s.handle(s.revokeClient))
}

type clientAnswer struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Kind    string     `json:"kind"`
	Events  []string   `json:"events"`
	Created time.Time  `json:"created"`
	Used    *time.Time `json:"used"`
	Revoked bool       `json:"revoked"`
}

func (s *Server) readClients(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	clients, err := s.control.Clients(r.Context(), membership.Project.ID)
	if err != nil {
		return nil, err
	}
	answer := []clientAnswer{}
	for _, each := range clients {
		answer = append(answer, clientAnswer{
			each.ID, each.Name, each.Kind.String(), each.Events, each.Created, each.Used, each.Revoked,
		})
	}
	return answer, nil
}

type newClientRequest struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Events []string `json:"events"`
}

type secretAnswer struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

func (s *Server) newClient(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[newClientRequest](r)
	if err != nil {
		return nil, err
	}
	kind, err := domain.NewClientKindFromValue(body.Kind)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	if body.Events == nil {
		body.Events = []string{}
	}
	client, secret, err := s.control.NewClient(r.Context(), membership.Project.ID, body.Name, kind, body.Events)
	if errors.Is(err, control.ErrTaken) {
		return nil, err
	}
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	if err := s.clientsChanged(r, membership); err != nil {
		return nil, err
	}
	return secretAnswer{client.ID, secret}, nil
}

// clientsChanged makes ingest follow a change at once.
func (s *Server) clientsChanged(r *http.Request, membership *control.Membership) error {
	open, err := s.tenant(r.Context(), membership.Project.ID)
	if err != nil {
		return err
	}
	return s.load(r.Context(), open)
}

type saveClientRequest struct {
	Events []string `json:"events"`
}

func (s *Server) saveClient(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[saveClientRequest](r)
	if err != nil {
		return nil, err
	}
	client, err := s.control.Client(r.Context(), membership.Project.ID, r.PathValue("client"))
	if err != nil {
		return nil, err
	}
	if err := s.control.SetClientEvents(r.Context(), client, body.Events); err != nil {
		return nil, refuse(http.StatusBadRequest, "%v", err)
	}
	return done{}, s.clientsChanged(r, membership)
}

func (s *Server) rotateClient(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	secret, err := s.control.RotateClient(r.Context(), membership.Project.ID, r.PathValue("client"))
	if err != nil {
		return nil, err
	}
	if err := s.clientsChanged(r, membership); err != nil {
		return nil, err
	}
	return secretAnswer{r.PathValue("client"), secret}, nil
}

func (s *Server) revokeClient(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	if err := s.control.RevokeClient(r.Context(), membership.Project.ID, r.PathValue("client")); err != nil {
		return nil, err
	}
	return done{}, s.clientsChanged(r, membership)
}
