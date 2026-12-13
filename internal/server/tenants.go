package server

import (
	"context"
	"fmt"
	"time"

	"github.com/meoyawn/duckfunnel/internal/control"
)

type heldClient struct {
	client control.Client
	// recorded is when the client's last use was written down.
	recorded time.Time
}

// loadClients reads the project's clients into memory so ingest authenticates without a lookup.
func (s *Server) loadClients(ctx context.Context) error {
	clients, err := s.control.Clients(ctx)
	if err != nil {
		return fmt.Errorf("clients: %w", err)
	}
	held := make(map[string]*heldClient, len(clients))
	for _, each := range clients {
		recorded := time.Time{}
		if each.Used != nil {
			recorded = *each.Used
		}
		held[each.ID] = &heldClient{each, recorded}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients = held
	return nil
}

// client is the one that an ID and a secret prove.
func (s *Server) client(id, secret string) (*control.Client, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.clients[id]
	if !ok || !held.client.Proves(secret) {
		return nil, false
	}
	return &held.client, true
}

// recordUse says whether a client's use is due to be written down.
func (s *Server) recordUse(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.clients[id]
	if !ok || now.Sub(held.recorded) < useRecordedEvery {
		return false
	}
	held.recorded = now
	return true
}
