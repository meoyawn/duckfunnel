package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

func (s *Server) routeTeam(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{project}/team", s.handle(s.readTeam))
	mux.HandleFunc("POST /api/projects/{project}/invites", s.handle(s.newInvite))
	mux.HandleFunc("DELETE /api/projects/{project}/invites/{invite}", s.handle(s.deleteInvite))
	mux.HandleFunc("PUT /api/projects/{project}/members/{user}", s.handle(s.setRole))
	mux.HandleFunc("DELETE /api/projects/{project}/members/{user}", s.handle(s.removeMember))
	mux.HandleFunc("POST /api/projects/{project}/members/{user}/link", s.handle(s.newSignInLink))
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
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	members, err := s.control.Members(r.Context(), membership.Project.ID)
	if err != nil {
		return nil, err
	}
	invites, err := s.control.Invites(r.Context(), membership.Project.ID)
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
	token, err := s.control.NewInvite(r.Context(), membership.Project.ID, role, label)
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
	_, membership, err := s.member(r, domain.RoleAdmin())
	if err != nil {
		return nil, err
	}
	return done{}, s.control.DeleteInvite(r.Context(), membership.Project.ID, r.PathValue("invite"))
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
	return done{}, s.control.SetRole(r.Context(), membership.Project.ID, r.PathValue("user"), role)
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
	return done{}, s.control.RemoveMember(r.Context(), membership.Project.ID, r.PathValue("user"))
}

// newSignInLink is for someone who lost their passkey.
//
// The link opens everything the person can open, so whoever makes it must own all of that already.
func (s *Server) newSignInLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, _, err := s.member(r, domain.RoleOwner())
	if err != nil {
		return nil, err
	}
	target := r.PathValue("user")
	if err := s.ownsAllOf(r.Context(), user.ID, target, r.PathValue("project")); err != nil {
		return nil, err
	}
	token, err := s.control.NewSignInLink(r.Context(), target, "made by "+user.Name)
	if err != nil {
		return nil, err
	}
	return linkURL{s.LinkURL(token)}, nil
}

func (s *Server) ownsAllOf(ctx context.Context, userID, target, project string) error {
	mine, err := s.control.Memberships(ctx, userID)
	if err != nil {
		return err
	}
	owned := map[string]bool{}
	for _, each := range mine {
		owned[each.Project.ID] = each.Role == domain.RoleOwner()
	}
	theirs, err := s.control.Memberships(ctx, target)
	if err != nil {
		return err
	}
	here := false
	for _, each := range theirs {
		here = here || each.Project.ID == project || each.Project.Slug == project
		if !owned[each.Project.ID] {
			return refuse(http.StatusForbidden, "they are also in a project you do not own, so you cannot sign them in")
		}
	}
	if !here {
		return control.ErrNotFound
	}
	return nil
}
