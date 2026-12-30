package e2e_test

import (
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type refusal struct{ ID, Reason string }

type sdkResult struct {
	Accepted, Duplicate, Dropped int
	Refused                      []refusal
}

// A backend's SDK sends history with the times it happened, sends one ID once, refuses one bad event alone instead of
// its whole batch, and a queue sends what waits when it closes. It says which app an event came from, who is here, and
// forgets who it is asked to.
// Each SDK's example does the same, and prints what became of it.
func TestBackendSDKs(t *testing.T) {
	t.Parallel()
	t.Run("Go", func(t *testing.T) {
		t.Parallel()
		program := filepath.Join(t.TempDir(), "example")
		build := exec.CommandContext(context.Background(), "go", "build", "-o", program, "./example")
		build.Dir = "../sdk/go"
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build the Go example: %v\n%s", err, output)
		}
		tryBackendSDK(t, program)
	})
	t.Run("JavaScript", func(t *testing.T) {
		t.Parallel()
		tryBackendSDK(t, "node", "../sdk/server/example/main.ts")
	})
}

func tryBackendSDK(t *testing.T, program string, args ...string) {
	t.Helper()
	s := newShop(t)
	args = append(args, "http://"+s.address, s.backend.ID, s.backend.Secret)
	output, err := exec.CommandContext(t.Context(), program, args...).Output()
	if err != nil {
		t.Fatalf("the example: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	expect(t, "lines", len(lines), 3)
	why := func(id, name string) []refusal {
		return []refusal{{ID: id, Reason: `events[0]: name "` + name + `" must be snake_case, 64 characters at most`}}
	}
	expectResults(t, "what sending did", lines[0],
		sdkResult{Accepted: 2, Duplicate: 1, Refused: why("bad:a1", "Not snake case")})
	expectResults(t, "what the queue did", lines[1], sdkResult{Accepted: 2}, sdkResult{Refused: why("Bad:s3", "Bad")})
	expect(t, "forgetting someone named twice", parse[struct{ Status int }](t, []byte(lines[2])).Status, 400)

	expect(t, "people here", read[online](s.owner, "/api/online").People, 1)
	forgotten := s.owner.post("/api/people/find", object{"query": "a2"})
	expect(t, "finding the one forgotten", forgotten.status, http.StatusNotFound)

	person := s.history("browser-1")
	expect(t, "events", len(person), 4)
	at := slices.IndexFunc(person, func(each personEvent) bool { return each.Name == "paid" })
	if at < 0 || person[at].Time != "2025-03-03T11:00:00Z" || person[at].Amount == nil || *person[at].Amount != 1900 {
		t.Fatalf("the payment, back then: %+v", person)
	}
	expect(t, "the system of the app they paid in", person[at].OS, "windows")
	expect(t, "its version", person[at].AppVersion, "1.4.2")
}

func expectResults(t *testing.T, what, line string, want ...sdkResult) {
	t.Helper()
	got := parse[[]sdkResult](t, []byte(line))
	if !slices.EqualFunc(got, want, func(a, b sdkResult) bool {
		return a.Accepted == b.Accepted && a.Duplicate == b.Duplicate && a.Dropped == b.Dropped &&
			slices.Equal(a.Refused, b.Refused)
	}) {
		t.Fatalf("%s: got %+v, want %+v", what, got, want)
	}
}

type personEvent struct {
	Time, Name, OS, AppVersion string
	Amount                     *int64
}

func (s *shop) history(id string) []personEvent {
	s.t.Helper()
	found := parse[struct{ Person string }](s.t, s.owner.post("/api/people/find", object{"query": id}).body)
	return read[struct{ Events []personEvent }](s.owner, "/api/people/"+found.Person).Events
}

// The Dart SDK keeps what it counted without a connection for the app's next run, and sends it then, by the server's
// clock when the device's is days off. It counts a daily event once, drops only the event duckfunnel refuses, says who
// is here, and has an install forgotten.
func TestDartSDK(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	get := exec.CommandContext(t.Context(), "dart", "pub", "get")
	get.Dir = "../sdk/dart"
	if output, err := get.CombinedOutput(); err != nil {
		t.Fatalf("get the Dart SDK's packages: %v\n%s", err, output)
	}
	began := time.Now().Add(-time.Minute)
	app := exec.CommandContext(t.Context(), "dart", "run", "example/main.dart",
		"http://"+s.address, s.phones.ID, s.phones.Secret, filepath.Join(t.TempDir(), "waiting.json"))
	app.Dir = "../sdk/dart"
	output, err := app.Output()
	if err != nil {
		t.Fatalf("the Dart example: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	expect(t, "events lost", len(lines), 1)
	expect(t, "the event lost", strings.HasPrefix(lines[0], "duckfunnel refused Not snake case with 400: "), true)

	var names []string
	for _, event := range s.history("phone-1") {
		names = append(names, event.Name)
		at, err := time.Parse(time.RFC3339, event.Time)
		if err != nil || at.Before(began) || at.After(time.Now().Add(time.Minute)) {
			t.Fatalf("%s is not by the server's clock: %s, %v", event.Name, event.Time, err)
		}
	}
	slices.Sort(names)
	expect(t, "events", strings.Join(names, " "), "app_opened played")
	expect(t, "people here", read[online](s.owner, "/api/online").People, 1)
	forgotten := s.owner.post("/api/people/find", object{"query": "phone-2"})
	expect(t, "finding the one forgotten", forgotten.status, http.StatusNotFound)
}
