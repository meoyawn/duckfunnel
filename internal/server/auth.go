package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

const maxName = 60

func (s *Server) routeAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/session", s.handle(s.session))
	mux.HandleFunc("POST /api/sign-in/key", s.handle(s.signInWithKey))
	mux.HandleFunc("POST /api/sign-in/start", s.handle(s.startSignIn))
	mux.HandleFunc("POST /api/sign-in/finish", s.handle(s.finishSignIn))
	mux.HandleFunc("POST /api/sign-out", s.handle(s.signOut))
	mux.HandleFunc("POST /api/passkeys", s.handle(s.newPasskeyLink))
	mux.HandleFunc("GET /api/links/{token}", s.handle(s.readLink))
	mux.HandleFunc("POST /api/links/{token}/start", s.handle(s.startLink))
	mux.HandleFunc("POST /api/links/{token}/finish", s.handle(s.finishLink))
	mux.HandleFunc("POST /api/links/{token}/join", s.handle(s.joinLink))
}

// cookieName is bound to the host when the dashboard is served over HTTPS.
func (s *Server) cookieName() string {
	if s.options.Base.Scheme == "https" {
		return "__Host-duckfunnel"
	}
	return "duckfunnel"
}

func (s *Server) setCookie(w http.ResponseWriter, token string, maxAge int) {
	//nolint:gosec // A cookie is secure whenever the dashboard is; only a development one is served over HTTP.
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: token, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: s.options.Base.Scheme == "https", SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) signIn(ctx context.Context, w http.ResponseWriter, userID string) error {
	token, expires, err := s.control.NewSession(ctx, userID)
	if err != nil {
		return err
	}
	s.setCookie(w, token, int(expires.Sub(nowUTC()).Seconds()))
	return nil
}

// user is who is signed in.
func (s *Server) user(r *http.Request) (*control.User, error) {
	cookie, err := r.Cookie(s.cookieName())
	if err != nil {
		return nil, refuse(http.StatusUnauthorized, "sign in first")
	}
	user, err := s.control.SessionUser(r.Context(), cookie.Value)
	if errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusUnauthorized, "sign in first")
	}
	return user, err
}

// member is the project of the request, when the signed-in user may do what it needs.
func (s *Server) member(r *http.Request, needed domain.Role) (*control.User, *control.Membership, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, nil, err
	}
	membership, err := s.membership(r.Context(), user.ID, r.PathValue("project"))
	if err != nil {
		return nil, nil, err
	}
	if !membership.Role.Covers(needed) {
		return nil, nil, refuse(http.StatusForbidden, "this needs the %s role", needed)
	}
	return user, membership, nil
}

// membership is a user's place in a project, by its ID or slug.
func (s *Server) membership(ctx context.Context, userID, project string) (*control.Membership, error) {
	all, err := s.control.Memberships(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Project.ID == project || all[i].Project.Slug == project {
			return &all[i], nil
		}
	}
	return nil, refuse(http.StatusNotFound, "project %q is not one of yours", cut(project, maxName))
}

type projectAnswer struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Logo is where its logo is, null when it has none.
	Logo *string `json:"logo"`
	Role string  `json:"role"`
}

func newProjectAnswer(project control.Project, role domain.Role) projectAnswer {
	answer := projectAnswer{ID: project.ID, Slug: project.Slug, Name: project.Name, Role: role.String()}
	if project.Logo != "" {
		answer.Logo = new("/api/projects/" + project.Slug + "/logo?v=" + project.Logo)
	}
	return answer
}

type userAnswer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sessionAnswer struct {
	User     *userAnswer     `json:"user"`
	Projects []projectAnswer `json:"projects"`
	// Passkeys says whether anyone here signs in with one.
	Passkeys bool `json:"passkeys"`
}

func (s *Server) session(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if known := (*problem)(nil); errors.As(err, &known) {
		passkeys, err := s.control.HasPasskeys(r.Context())
		return sessionAnswer{Projects: []projectAnswer{}, Passkeys: passkeys}, err
	}
	if err != nil {
		return nil, err
	}
	memberships, err := s.control.Memberships(r.Context(), user.ID)
	if err != nil {
		return nil, err
	}
	answer := sessionAnswer{User: &userAnswer{user.ID, user.Name}, Projects: []projectAnswer{}}
	for _, each := range memberships {
		answer.Projects = append(answer.Projects, newProjectAnswer(each.Project, each.Role))
	}
	return answer, nil
}

type ceremonyAnswer struct {
	Ceremony string `json:"ceremony"`
	Options  any    `json:"options"`
}

type ceremonyRequest struct {
	Ceremony   string          `json:"ceremony"`
	Credential json.RawMessage `json:"credential"`
}

func (s *Server) guess(r *http.Request) error {
	if !s.limits.allow("sign-in "+s.caller(r), guessPerSecond, guessBurst) {
		return refuse(http.StatusTooManyRequests, "too many tries, slow down")
	}
	return nil
}

type keyRequest struct {
	Key string `json:"key"`
}

func (s *Server) signInWithKey(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.guess(r); err != nil {
		return nil, err
	}
	body, err := decode[keyRequest](r)
	if err != nil {
		return nil, err
	}
	// A pasted key may bring a space or a line break along.
	id, err := s.control.KeyUser(r.Context(), strings.TrimSpace(body.Key))
	if errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusUnauthorized, "this key is not known here")
	}
	if err != nil {
		return nil, err
	}
	return done{}, s.signIn(r.Context(), w, id)
}

func (s *Server) startSignIn(_ http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.guess(r); err != nil {
		return nil, err
	}
	passkeys, err := s.control.HasPasskeys(r.Context())
	if err != nil {
		return nil, err
	}
	if !passkeys {
		return nil, refuse(http.StatusNotFound, "nobody signs in with a passkey here")
	}
	options, session, err := s.passkeys.BeginDiscoverableLogin()
	if err != nil {
		return nil, err
	}
	token, err := s.control.NewCeremony(r.Context(), control.Ceremony{Session: *session})
	if err != nil {
		return nil, err
	}
	return ceremonyAnswer{token, options.Response}, nil
}

func (s *Server) finishSignIn(w http.ResponseWriter, r *http.Request) (any, error) {
	body, err := decode[ceremonyRequest](r)
	if err != nil {
		return nil, err
	}
	ceremony, err := s.control.TakeCeremony(r.Context(), body.Ceremony)
	if errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusBadRequest, "this took too long, try again")
	}
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body.Credential)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "the passkey's answer cannot be read")
	}
	var owner *control.User
	credential, err := s.passkeys.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		var err error
		owner, err = s.control.UserByHandle(r.Context(), handle)
		return owner, err
	}, ceremony.Session, parsed)
	if err != nil {
		return nil, refuse(http.StatusUnauthorized, "this passkey is not known here")
	}
	if credential.Authenticator.CloneWarning {
		return nil, refuse(http.StatusUnauthorized, "this passkey seems to have been copied")
	}
	if err := s.control.UsePasskey(r.Context(), credential); err != nil {
		return nil, err
	}
	return done{}, s.signIn(r.Context(), w, owner.ID)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) (any, error) {
	if cookie, err := r.Cookie(s.cookieName()); err == nil {
		if err := s.control.EndSession(r.Context(), cookie.Value); err != nil {
			return nil, err
		}
	}
	s.setCookie(w, "", -1)
	return done{}, nil
}

// newPasskeyLink lets whoever is signed in add a passkey of their own.
func (s *Server) newPasskeyLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	token, err := s.control.NewSignInLink(r.Context(), user.ID, "made by "+user.Name)
	if err != nil {
		return nil, err
	}
	return linkURL{s.LinkURL(token)}, nil
}

type linkAnswer struct {
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Role    string `json:"role"`
	User    string `json:"user"`
	// SignedInAs is who would join without a new passkey.
	SignedInAs string `json:"signedInAs"`
}

func (s *Server) link(r *http.Request) (*control.Link, error) {
	if err := s.guess(r); err != nil {
		return nil, err
	}
	link, err := s.control.Link(r.Context(), r.PathValue("token"))
	if errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusNotFound, "this link was already used, or is older than 7 days")
	}
	return link, err
}

func (s *Server) readLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	link, err := s.link(r)
	if err != nil {
		return nil, err
	}
	answer := linkAnswer{
		Kind: link.Kind.String(), Project: link.ProjectName, Role: link.Role.String(), User: link.UserName,
	}
	if user, err := s.user(r); err == nil {
		answer.SignedInAs = user.Name
	}
	return answer, nil
}

type startLinkRequest struct {
	Name string `json:"name"`
}

func (s *Server) startLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	body, err := decode[startLinkRequest](r)
	if err != nil {
		return nil, err
	}
	link, err := s.link(r)
	if err != nil {
		return nil, err
	}
	var user *control.User
	if link.Kind == domain.LinkSignIn() {
		user, err = s.control.User(r.Context(), link.UserID)
		if err != nil {
			return nil, err
		}
	} else {
		name := strings.TrimSpace(body.Name)
		if name == "" || len(name) > maxName {
			return nil, refuse(http.StatusBadRequest, "name must be 1 to %d characters", maxName)
		}
		user = control.NewUser(name)
	}
	options, session, err := s.passkeys.BeginRegistration(user,
		webauthn.WithExclusions(webauthn.Credentials(user.Passkeys).CredentialDescriptors()),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation))
	if err != nil {
		return nil, err
	}
	token, err := s.control.NewCeremony(r.Context(), control.Ceremony{
		Session: *session, Link: r.PathValue("token"), UserID: user.ID, Name: user.Name,
	})
	if err != nil {
		return nil, err
	}
	return ceremonyAnswer{token, options.Response}, nil
}

func (s *Server) finishLink(w http.ResponseWriter, r *http.Request) (any, error) {
	body, err := decode[ceremonyRequest](r)
	if err != nil {
		return nil, err
	}
	if _, err := s.link(r); err != nil {
		return nil, err
	}
	ceremony, err := s.control.TakeCeremony(r.Context(), body.Ceremony)
	if errors.Is(err, control.ErrNotFound) {
		return nil, refuse(http.StatusBadRequest, "this took too long, try again")
	}
	if err != nil {
		return nil, err
	}
	user := &control.User{ID: ceremony.UserID, Name: ceremony.Name, Handle: ceremony.Session.UserID}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body.Credential)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "the passkey's answer cannot be read")
	}
	credential, err := s.passkeys.CreateCredential(user, ceremony.Session, parsed)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, "the passkey could not be made")
	}
	if err := s.control.Redeem(r.Context(), r.PathValue("token"), ceremony, user, credential); err != nil {
		return nil, err
	}
	return done{}, s.signIn(r.Context(), w, user.ID)
}

// joinLink uses an invite up for someone who already has a passkey.
func (s *Server) joinLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	user, err := s.user(r)
	if err != nil {
		return nil, err
	}
	link, err := s.link(r)
	if err != nil {
		return nil, err
	}
	if link.Kind != domain.LinkInvite() {
		return nil, refuse(http.StatusBadRequest, "this link is not an invite")
	}
	return done{}, s.control.Join(r.Context(), r.PathValue("token"), user.ID)
}
