package server

import (
	"net/http"
	"strings"
	"time"
)

func (s *Server) routeTokens(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tokens", s.handle(s.readTokens))
	mux.HandleFunc("POST /api/tokens", s.handle(s.newToken))
	mux.HandleFunc("DELETE /api/tokens/{token}", s.handle(s.deleteToken))
}

type tokenAnswer struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Program bool       `json:"program"`
	Created time.Time  `json:"created"`
	Expires time.Time  `json:"expires"`
	Used    *time.Time `json:"used"`
}

func (s *Server) readTokens(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	tokens, err := s.control.Tokens(r.Context(), user.ID)
	if err != nil {
		return nil, err
	}
	answer := []tokenAnswer{}
	for _, each := range tokens {
		answer = append(answer, tokenAnswer{
			each.ID, each.Name, each.OAuthClient != "", each.Created, each.Expires, each.Used,
		})
	}
	return answer, nil
}

type newTokenRequest struct {
	Name string `json:"name"`
}

type newTokenAnswer struct {
	Token string `json:"token"`
}

func (s *Server) newToken(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	body, err := decode[newTokenRequest](r)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > maxName {
		return nil, refuse(http.StatusBadRequest, "name must be 1 to %d characters", maxName)
	}
	token, err := s.control.NewAPIToken(r.Context(), user.ID, name)
	if err != nil {
		return nil, err
	}
	return newTokenAnswer{token}, nil
}

func (s *Server) deleteToken(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	return done{}, s.control.DeleteToken(r.Context(), user.ID, r.PathValue("token"))
}
