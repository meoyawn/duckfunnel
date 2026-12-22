package e2e_test

import (
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The Go SDK sends history with the times it happened, sends one ID once, refuses one bad event alone instead of
// its whole batch, and a Queue sends what waits when it closes. It says who is here, and forgets who it is asked to.
func TestGoSDK(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	program := filepath.Join(t.TempDir(), "example")
	build := exec.CommandContext(context.Background(), "go", "build", "-o", program, "./example")
	build.Dir = "../sdk/go"
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the Go example: %v\n%s", err, output)
	}
	output, err := exec.CommandContext(t.Context(), program, "http://"+s.address, s.backend.ID, s.backend.Secret).Output()
	if err != nil {
		t.Fatalf("the Go example: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	expect(t, "lines", len(lines), 3)
	why := func(name string) string {
		return `events[0]: name \"` + name + `\" must be snake_case, 64 characters at most`
	}
	expect(t, "what Send did", lines[0], `[{"Accepted":2,"Duplicate":1,"Dropped":0,`+
		`"Refused":[{"ID":"bad:a1","Reason":"`+why("Not snake case")+`"}]}]`)
	expect(t, "what the Queue did", lines[1], `[{"Accepted":2,"Duplicate":0,"Dropped":0,"Refused":null},`+
		`{"Accepted":0,"Duplicate":0,"Dropped":0,"Refused":[{"ID":"Bad:s3","Reason":"`+why("Bad")+`"}]}]`)

	expect(t, "forgetting someone named twice", strings.HasPrefix(lines[2], `{"Status":400,"Reason":"`), true)
	expect(t, "people here", read[online](s.owner, "/api/online").People, 1)
	forgotten := s.owner.post("/api/people/find", object{"query": "a2"})
	expect(t, "finding the one forgotten", forgotten.status, http.StatusNotFound)

	type event struct {
		Time, Name string
		Amount     *int64
	}
	person := read[struct{ Events []event }](s.owner, "/api/people/"+
		parse[struct{ Person string }](t, s.owner.post("/api/people/find", object{"query": "browser-1"}).body).Person)
	expect(t, "events", len(person.Events), 4)
	at := slices.IndexFunc(person.Events, func(each event) bool { return each.Name == "paid" })
	if at < 0 || person.Events[at].Time != "2025-03-03T11:00:00Z" || person.Events[at].Amount == nil ||
		*person.Events[at].Amount != 1900 {
		t.Fatalf("the payment, back then: %+v", person.Events)
	}
}
