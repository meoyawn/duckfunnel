package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

func (s *Server) routeTeam(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/team", s.handle(s.readTeam))
	mux.HandleFunc("POST /api/invites", s.handle(s.newInvite))
	mux.HandleFunc("DELETE /api/invites/{invite}", s.handle(s.deleteInvite))
	mux.HandleFunc("PUT /api/members/{user}", s.handle(s.setRole))
	mux.HandleFunc("DELETE /api/members/{user}", s.handle(s.removeMember))
	mux.HandleFunc("POST /api/members/{user}/link", s.handle(s.newSignInLink))
}

type memberAnswer struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Role   string    `json:"role"`
	Joined time.Time `json:"joined"`
}

type inviteAnswer struct {
	ID      string    `json:"id"`
	Label   string    `json:"label"`
	Role    string    `json:"role"`
	Expires time.Time `json:"expires"`
}

type teamAnswer struct {
	Members []memberAnswer `json:"members"`
	Invites []inviteAnswer `json:"invites"`
}

func (s *Server) readTeam(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
		return nil, err
	}
	members, err := s.control.Members(r.Context())
	if err != nil {
		return nil, err
	}
	invites, err := s.control.Invites(r.Context())
	if err != nil {
		return nil, err
	}
	answer := teamAnswer{Members: []memberAnswer{}, Invites: []inviteAnswer{}}
	for _, each := range members {
		answer.Members = append(answer.Members, memberAnswer{each.UserID, each.Name, each.Role.String(), each.Joined})
	}
	for _, each := range invites {
		answer.Invites = append(answer.Invites, inviteAnswer{each.ID, each.Label, each.Role.String(), each.Expires})
	}
	return answer, nil
}

// LinkURL is the page a single-use link opens.
func (s *Server) LinkURL(token string) string { return s.options.Base.JoinPath("join", token).String() }

type inviteRequest struct {
	Role  string `json:"role"`
	Label string `json:"label"`
}

type linkURL struct {
	URL string `json:"url"`
}

func (s *Server) newInvite(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	body, err := decode[inviteRequest](r)
	if err != nil {
		return nil, err
	}
	role, err := s.grantable(membership, body.Role)
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(body.Label)
	if len(label) > maxName {
		return nil, refuse(http.StatusBadRequest, "label is longer than %d characters", maxName)
	}
	token, err := s.control.NewInvite(r.Context(), role, label)
	if err != nil {
		return nil, err
	}
	return linkURL{s.LinkURL(token)}, nil
}

// grantable is a role the member may give: never more than their own.
func (s *Server) grantable(membership *control.Membership, value string) (domain.Role, error) {
	role, err := domain.NewRoleFromValue(value)
	if err != nil {
		return domain.Role{}, refuse(http.StatusBadRequest, "%v", err)
	}
	if !membership.Role.Covers(role) {
		return domain.Role{}, refuse(http.StatusForbidden, "the %s role is more than your own", role)
	}
	return role, nil
}

func (s *Server) deleteInvite(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, _, err := s.member(r, domain.RoleAdmin()); err != nil {
		return nil, err
	}
	return done{}, s.control.DeleteInvite(r.Context(), r.PathValue("invite"))
}

type roleRequest struct {
	Role string `json:"role"`
}

func (s *Server) setRole(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleOwner())
	if err != nil {
		return nil, err
	}
	body, err := decode[roleRequest](r)
	if err != nil {
		return nil, err
	}
	role, err := s.grantable(membership, body.Role)
	if err != nil {
		return nil, err
	}
	return done{}, s.control.SetRole(r.Context(), r.PathValue("user"), role)
}

func (s *Server) removeMember(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, err
	}
	// Anyone may leave; only an owner may remove someone else.
	if r.PathValue("user") != user.ID && !membership.Role.Covers(domain.RoleOwner()) {
		return nil, refuse(http.StatusForbidden, "this needs the %s role", domain.RoleOwner())
	}
	return done{}, s.control.RemoveMember(r.Context(), r.PathValue("user"))
}

// newSignInLink is for someone who lost their passkey.
func (s *Server) newSignInLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, _, err := s.member(r, domain.RoleOwner())
	if err != nil {
		return nil, err
	}
	target := r.PathValue("user")
	if _, err := s.control.Membership(r.Context(), target); err != nil {
		return nil, err
	}
	token, err := s.control.NewSignInLink(r.Context(), target, "made by "+user.Name)
	if err != nil {
		return nil, err
	}
	return linkURL{s.LinkURL(token)}, nil
}
