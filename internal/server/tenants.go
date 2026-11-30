package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

// tenant is a project kept open: with it in memory, an event is authenticated and stored without a lookup.
type tenant struct {
	id        string
	warehouse *warehouse.Warehouse
	presence  *presence

	mu      sync.Mutex
	project *control.Project
	clients map[string]*heldClient
}

type heldClient struct {
	client control.Client
	// recorded is when the client's last use was written down.
	recorded time.Time
}

// tenant opens a project once.
func (s *Server) tenant(ctx context.Context, projectID string) (*tenant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if open, ok := s.tenants[projectID]; ok {
		return open, nil
	}
	project, err := s.control.Project(ctx, projectID)
	if err != nil {
		return nil, err
	}
	open := &tenant{id: project.ID, project: project, presence: newPresence()}
	if err := s.load(ctx, open); err != nil {
		return nil, err
	}
	open.warehouse, err = warehouse.Open(filepath.Join(s.options.Data, projectsPath, project.ID))
	if err != nil {
		return nil, err
	}
	s.tenants[project.ID] = open
	return open, nil
}

// warehouse is a project's events.
func (s *Server) warehouse(ctx context.Context, projectID string) (*warehouse.Warehouse, error) {
	open, err := s.tenant(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return open.warehouse, nil
}

// opened is a project that is already in memory.
func (s *Server) opened(projectID string) *tenant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tenants[projectID]
}

// load reads a project's clients again, after one of them changed.
func (s *Server) load(ctx context.Context, into *tenant) error {
	clients, err := s.control.Clients(ctx, into.id)
	if err != nil {
		return fmt.Errorf("clients of project %s: %w", into.id, err)
	}
	held := make(map[string]*heldClient, len(clients))
	for _, each := range clients {
		recorded := time.Time{}
		if each.Used != nil {
			recorded = *each.Used
		}
		held[each.ID] = &heldClient{each, recorded}
	}
	into.mu.Lock()
	defer into.mu.Unlock()
	into.clients = held
	return nil
}

// client is the one that an ID and a secret prove.
func (t *tenant) client(id, secret string) (*control.Client, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	held, ok := t.clients[id]
	if !ok || !held.client.Proves(secret) {
		return nil, false
	}
	return &held.client, true
}

// recordUse says whether a client's use is due to be written down.
func (t *tenant) recordUse(id string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	held, ok := t.clients[id]
	if !ok || now.Sub(held.recorded) < useRecordedEvery {
		return false
	}
	held.recorded = now
	return true
}
