package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	scopeRead       = "read"
	mcpPath         = "/mcp"
	resourcePath    = "/.well-known/oauth-protected-resource"
	challengeLength = 43
	maxState        = 2000
	maxForm         = 16 << 10
)

func (s *Server) routeOAuth(mux *http.ServeMux) {
	resource := s.byOrigin(func(origin string) http.Handler {
		return auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
			Resource: origin + mcpPath, AuthorizationServers: []string{s.issuer()}, ScopesSupported: []string{scopeRead},
			BearerMethodsSupported: []string{"header"}, ResourceName: "duckfunnel",
		})
	})
	mux.Handle(resourcePath, resource)
	mux.Handle(resourcePath+mcpPath, resource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.authorizationServer)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server"+mcpPath, s.authorizationServer)
	mux.HandleFunc("POST /oauth/register", s.register)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/revoke", s.revoke)

	protect := http.NewCrossOriginProtection()
	// The page itself is the dashboard's, at /oauth/authorize.
	mux.Handle("GET /api/oauth/request", s.handle(s.readAuthorization))
	mux.Handle("POST /api/oauth/approve", protect.Handler(s.handle(s.approve)))
}

func (s *Server) issuer() string { return origin(s.options.Base) }

func origin(public *url.URL) string { return public.Scheme + "://" + public.Host }

// byOrigin answers each public origin the MCP is served at with its own handler, and anything else as Base.
func (s *Server) byOrigin(handler func(origin string) http.Handler) http.Handler {
	fallback, hosts := handler(s.issuer()), map[string]http.Handler{}
	for _, public := range s.options.MCPOrigins {
		hosts[strings.ToLower(public.Host)] = handler(origin(public))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if found, ok := hosts[strings.ToLower(r.Host)]; ok {
			found.ServeHTTP(w, r)
			return
		}
		fallback.ServeHTTP(w, r)
	})
}

// served says whether an authorization's resource is this server: its origin or the MCP at any of its origins.
func (s *Server) served(resource string) bool {
	if resource == s.issuer() || resource == s.issuer()+mcpPath {
		return true
	}
	return slices.ContainsFunc(s.options.MCPOrigins, func(public *url.URL) bool {
		return resource == origin(public)+mcpPath
	})
}

// serverMetadata leaves out the key set this server doesn't have: go-sdk sends
// an empty jwks_uri, which programs that read it as a URL refuse.
type serverMetadata struct {
	oauthex.AuthServerMeta

	KeySet *string `json:"jwks_uri,omitempty"`
}

func (s *Server) authorizationServer(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	respond(w, serverMetadata{
		Issuer:                                     s.issuer(),
		AuthorizationEndpoint:                      s.issuer() + "/oauth/authorize",
		TokenEndpoint:                              s.issuer() + "/oauth/token",
		RegistrationEndpoint:                       s.issuer() + "/oauth/register",
		RevocationEndpoint:                         s.issuer() + "/oauth/revoke",
		ScopesSupported:                            []string{scopeRead},
		ResponseTypesSupported:                     []string{"code"},
		ResponseModesSupported:                     []string{"query"},
		GrantTypesSupported:                        []string{"authorization_code", "refresh_token"},
		TokenEndpointAuthMethodsSupported:          []string{"none"},
		RevocationEndpointAuthMethodsSupported:     []string{"none"},
		CodeChallengeMethodsSupported:              []string{"S256"},
		ClientIDMetadataDocumentSupported:          true,
		AuthorizationResponseIssParameterSupported: true,
	})
}

// oauthFail answers the way OAuth programs expect.
func oauthFail(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": description})
}

type registration struct {
	Name      string   `json:"client_name"`
	Redirects []string `json:"redirect_uris"`
}

type registered struct {
	ID            string   `json:"client_id"`
	Name          string   `json:"client_name"`
	Redirects     []string `json:"redirect_uris"`
	AuthMethod    string   `json:"token_endpoint_auth_method"`
	GrantTypes    []string `json:"grant_types"`
	ResponseTypes []string `json:"response_types"`
}

// register is for programs that have no document of their own.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.limits.allow("register "+s.caller(r), guessPerSecond, guessBurst) {
		oauthFail(w, http.StatusTooManyRequests, "slow_down", "too many registrations")
		return
	}
	var body registration
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxForm)).Decode(&body); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_client_metadata", "the body is not JSON")
		return
	}
	if err := validRedirects(body.Redirects); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
		return
	}
	client, err := s.control.NewOAuthClient(r.Context(), programName(body.Name, "A program"), body.Redirects)
	if err != nil {
		s.log.ErrorContext(r.Context(), "register OAuth client", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "something went wrong")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(registered{
		client.ID, client.Name, client.Redirects, "none",
		[]string{"authorization_code", "refresh_token"},
		[]string{"code"},
	})
}

// authorization is a program's request for access, checked.
type authorization struct {
	client    *control.OAuthClient
	redirect  string
	state     string
	challenge string
}

// authorization checks a request before anything is shown: until then, nothing may be sent to its redirect.
func (s *Server) authorization(r *http.Request, query url.Values) (*authorization, error) {
	client, err := s.program(r.Context(), query.Get("client_id"))
	if err != nil {
		return nil, err
	}
	asked := &authorization{
		client: client, redirect: query.Get("redirect_uri"), state: query.Get("state"),
		challenge: query.Get("code_challenge"),
	}
	if !redirectAllowed(client, asked.redirect) {
		return nil, refuse(http.StatusBadRequest,
			"redirect_uri %q is not one the program registered", cut(asked.redirect, maxPath))
	}
	if query.Get("response_type") != "code" {
		return nil, refuse(http.StatusBadRequest, "response_type %q must be code", cut(query.Get("response_type"), maxName))
	}
	if query.Get("code_challenge_method") != "S256" || len(asked.challenge) != challengeLength {
		return nil, refuse(http.StatusBadRequest, "code_challenge must be an S256 one")
	}
	if resource := query.Get("resource"); resource != "" && !s.served(resource) {
		return nil, refuse(http.StatusBadRequest, "resource %q is not this server's", cut(resource, maxPath))
	}
	if len(asked.state) > maxState {
		return nil, refuse(http.StatusBadRequest, "state is longer than %d characters", maxState)
	}
	return asked, nil
}

type authorizationAnswer struct {
	Program string `json:"program"`
	Host    string `json:"host"`
	Project string `json:"project"`
}

func (s *Server) readAuthorization(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, membership, err := s.member(r, domain.RoleViewer())
	if err != nil {
		return nil, err
	}
	asked, err := s.authorization(r, r.URL.Query())
	if err != nil {
		return nil, err
	}
	answer := authorizationAnswer{Program: asked.client.Name, Host: asked.redirect, Project: membership.Project.Name}
	if parsed, err := url.Parse(asked.redirect); err == nil && parsed.Host != "" {
		answer.Host = parsed.Host
	}
	return answer, nil
}

type approval struct {
	Query string `json:"query"`
	Allow bool   `json:"allow"`
}

// approve turns a person's answer into the address that takes it back to the program.
func (s *Server) approve(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	body, err := decode[approval](r)
	if err != nil {
		return nil, err
	}
	query, err := url.ParseQuery(body.Query)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "query cannot be read")
	}
	asked, err := s.authorization(r, query)
	if err != nil {
		return nil, err
	}
	back, err := url.Parse(asked.redirect)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "redirect_uri cannot be read")
	}
	answer := back.Query()
	answer.Set("iss", s.issuer())
	if asked.state != "" {
		answer.Set("state", asked.state)
	}
	if body.Allow {
		code, err := s.control.NewCode(r.Context(), control.Grant{
			ClientID: asked.client.ID, ClientName: asked.client.Name, UserID: user.ID,
			Redirect: asked.redirect, Challenge: asked.challenge,
		})
		if err != nil {
			return nil, err
		}
		answer.Set("code", code)
	} else {
		answer.Set("error", "access_denied")
	}
	back.RawQuery = answer.Encode()
	return linkURL{back.String()}, nil
}

type tokens struct {
	Access  string `json:"access_token"`
	Type    string `json:"token_type"`
	Expires int    `json:"expires_in"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if !s.limits.allow("token "+s.caller(r), guessPerSecond, guessBurst) {
		oauthFail(w, http.StatusTooManyRequests, "slow_down", "too many requests")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "the body is not a form")
		return
	}
	var issued *control.Issued
	var err error
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		issued, err = s.exchange(r)
	case "refresh_token":
		issued, err = s.control.Refresh(r.Context(), r.PostForm.Get("client_id"), r.PostForm.Get("refresh_token"))
	default:
		oauthFail(w, http.StatusBadRequest, "unsupported_grant_type",
			"grant_type must be authorization_code or refresh_token")
		return
	}
	if errors.Is(err, control.ErrNotFound) {
		oauthFail(w, http.StatusBadRequest, "invalid_grant", "the code or token is not valid any more")
		return
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "issue tokens", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "something went wrong")
		return
	}
	respond(w, tokens{issued.Access, "Bearer", int(issued.Life.Seconds()), issued.Refresh, scopeRead})
}

// exchange trades a code for tokens, once, for the program that asked for it.
func (s *Server) exchange(r *http.Request) (*control.Issued, error) {
	grant, err := s.control.TakeCode(r.Context(), r.PostForm.Get("code"))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	proved := subtle.ConstantTimeCompare([]byte(challenge), []byte(grant.Challenge)) == 1
	if !proved || grant.ClientID != r.PostForm.Get("client_id") || grant.Redirect != r.PostForm.Get("redirect_uri") {
		return nil, control.ErrNotFound
	}
	return s.control.Issue(r.Context(), grant)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	if err := r.ParseForm(); err != nil {
		oauthFail(w, http.StatusBadRequest, "invalid_request", "the body is not a form")
		return
	}
	if err := s.control.RevokeOAuth(r.Context(), r.PostForm.Get("token")); err != nil {
		s.log.ErrorContext(r.Context(), "revoke token", "error", err)
		oauthFail(w, http.StatusInternalServerError, "server_error", "something went wrong")
		return
	}
	respond(w, done{})
}
