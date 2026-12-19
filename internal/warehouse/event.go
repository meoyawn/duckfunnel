package warehouse

import (
	"time"

	"github.com/google/uuid"
)

// Touch is how a person came to a page.
type Touch struct {
	Channel  string `json:"channel,omitempty"`
	Referrer string `json:"referrer,omitempty"`
	Source   string `json:"source,omitempty"`
	Medium   string `json:"medium,omitempty"`
	Campaign string `json:"campaign,omitempty"`
	Term     string `json:"term,omitempty"`
	Content  string `json:"content,omitempty"`
}

// Event is one thing that happened, ready to store.
type Event struct {
	ID       uuid.UUID
	Time     time.Time
	Received time.Time
	// Source is the name of the client that sent it.
	Source string
	Name   string

	Visitor string
	Install string
	Account string
	// Email is a keyed hash, never an address.
	Email string
	// Hide takes the person it is about out of the reports, for good: the project's own people.
	Hide bool

	Path string
	// Touch says how a page was reached; a page without one was reached from the same site.
	Touch *Touch

	Country    string
	OS         string
	OSVersion  string
	Browser    string
	Device     string
	AppVersion string

	// Amount is in the currency's smallest unit.
	Amount     *int64
	Currency   string
	Properties string
}
