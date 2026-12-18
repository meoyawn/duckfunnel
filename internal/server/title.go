package server

import (
	"context"
	"strings"
	"sync"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// analytics is what people and agents call an installation: the product it measures, such as Listenbox Analytics.
func analytics(project string) string { return project + " Analytics" }

// slug is a title as an identifier, such as listenbox-analytics.
func slug(title string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), "-")
}

// title reads the project's name now, so renaming it in settings renames the installation at once.
func (s *Server) title(ctx context.Context) string {
	project, err := s.control.Project(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "read the project's name", "error", err)
		return analytics(s.project.Name)
	}
	return analytics(project.Name)
}

// agents keeps the MCP server for the current title, and makes another when the project is renamed.
type agents struct {
	make   func(title string) *mcp.Server
	mu     sync.Mutex
	title  string
	server *mcp.Server
}

func (a *agents) named(title string) *mcp.Server {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.server == nil || a.title != title {
		a.title, a.server = title, a.make(title)
	}
	return a.server
}
