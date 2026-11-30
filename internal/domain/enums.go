// Package domain holds the types every other package agrees on.
package domain

import "fmt"

const (
	roleOwner  = "owner"
	roleAdmin  = "admin"
	roleViewer = "viewer"

	kindServer = "server"
	kindPublic = "public"

	linkInvite = "invite"
	linkSignIn = "sign-in"

	aliasAccount = "account"
	aliasEmail   = "email"
	aliasInstall = "install"
	aliasVisitor = "visitor"
)

const (
	rankViewer = iota + 1
	rankAdmin
	rankOwner
)

// Role is what a member may do in a project.
type Role struct{ value string }

// RoleOwner may do everything, including removing owners and the project.
func RoleOwner() Role { return Role{roleOwner} }

// RoleAdmin may manage clients, settings and the team.
func RoleAdmin() Role { return Role{roleAdmin} }

// RoleViewer may read reports.
func RoleViewer() Role { return Role{roleViewer} }

// NewRoleFromValue parses a stored or submitted role.
func NewRoleFromValue(value string) (Role, error) {
	switch value {
	case roleOwner, roleAdmin, roleViewer:
		return Role{value}, nil
	default:
		return Role{}, fmt.Errorf("role %q is not one of owner, admin, viewer", value)
	}
}

func (r Role) String() string { return r.value }

// Covers reports whether a member with this role may do what needs the other.
func (r Role) Covers(needed Role) bool { return r.rank() >= needed.rank() }

func (r Role) rank() int {
	switch r.value {
	case roleOwner:
		return rankOwner
	case roleAdmin:
		return rankAdmin
	case roleViewer:
		return rankViewer
	default:
		return 0
	}
}

// ClientKind is how far a client's word is trusted.
type ClientKind struct{ value string }

// ClientServer keeps its secret on a server, so it may name accounts and payments.
func ClientServer() ClientKind { return ClientKind{kindServer} }

// ClientPublic ships its secret to people, so it may only send allow-listed events about an install.
func ClientPublic() ClientKind { return ClientKind{kindPublic} }

// NewClientKindFromValue parses a stored or submitted client kind.
func NewClientKindFromValue(value string) (ClientKind, error) {
	switch value {
	case kindServer, kindPublic:
		return ClientKind{value}, nil
	default:
		return ClientKind{}, fmt.Errorf("client kind %q is not one of server, public", value)
	}
}

func (k ClientKind) String() string { return k.value }

// LinkKind is what a single-use link does.
type LinkKind struct{ value string }

// LinkInvite lets a new person join a project.
func LinkInvite() LinkKind { return LinkKind{linkInvite} }

// LinkSignIn lets an existing person add a passkey, when the old one is lost.
func LinkSignIn() LinkKind { return LinkKind{linkSignIn} }

// NewLinkKindFromValue parses a stored link kind.
func NewLinkKindFromValue(value string) (LinkKind, error) {
	switch value {
	case linkInvite, linkSignIn:
		return LinkKind{value}, nil
	default:
		return LinkKind{}, fmt.Errorf("link kind %q is not one of invite, sign-in", value)
	}
}

func (k LinkKind) String() string { return k.value }

// AliasKind is one of the identifiers that can name a person.
type AliasKind struct{ value string }

// AliasAccount is an account in the customer's own product.
func AliasAccount() AliasKind { return AliasKind{aliasAccount} }

// AliasEmail is a keyed hash of an email address.
func AliasEmail() AliasKind { return AliasKind{aliasEmail} }

// AliasInstall is one installed app.
func AliasInstall() AliasKind { return AliasKind{aliasInstall} }

// AliasVisitor is one browser.
func AliasVisitor() AliasKind { return AliasKind{aliasVisitor} }

// NewAliasKindFromValue parses a stored or submitted alias kind.
func NewAliasKindFromValue(value string) (AliasKind, error) {
	switch value {
	case aliasAccount, aliasEmail, aliasInstall, aliasVisitor:
		return AliasKind{value}, nil
	default:
		return AliasKind{}, fmt.Errorf("alias kind %q is not one of account, email, install, visitor", value)
	}
}

func (k AliasKind) String() string { return k.value }
