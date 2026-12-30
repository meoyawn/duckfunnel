// Sends events to the duckfunnel server at the address given, as the server client whose ID and secret follow: what
// the server's own tests run to see a Go program's events arrive. It prints what became of them, a line of JSON for
// Send and one for a Queue. Then it says who is here, has someone forgotten, and prints why duckfunnel won't forget
// someone named twice.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	duckfunnel "github.com/meoyawn/duckfunnel/sdk/go"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: example ORIGIN ID SECRET")
	}
	server, err := url.Parse(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	client := duckfunnel.New(server, os.Args[2], os.Args[3], duckfunnel.Options{AtOnce: 2})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	joined := time.Date(2025, time.March, 3, 10, 0, 0, 0, time.UTC)
	sent, err := client.Send(ctx,
		duckfunnel.Event{ID: "signed_up:a1", Name: "signed_up", Time: joined, Account: "a1", Install: "browser-1"},
		duckfunnel.Event{ID: "bad:a1", Name: "Not snake case", Account: "a1"},
		duckfunnel.Event{
			ID: "paid:in_1", Name: "paid", Time: joined.Add(time.Hour), Account: "a1", Amount: 1900, Currency: "usd",
			OS: "windows", AppVersion: "1.4.2",
		},
		duckfunnel.Event{ID: "signed_up:a1", Name: "signed_up", Time: joined, Account: "a1"},
	)
	if err != nil {
		log.Fatal(err)
	}
	show(sent)

	var reported []duckfunnel.Result
	queue := client.Queue(duckfunnel.QueueOptions{Every: time.Hour, Report: func(result duckfunnel.Result, err error) {
		if err != nil {
			log.Fatal(err)
		}
		reported = append(reported, result)
	}})
	for _, id := range []string{"show_created:s1", "show_created:s2", "Bad:s3"} {
		name, _, _ := strings.Cut(id, ":")
		queue.Track(duckfunnel.Event{ID: id, Name: name, Account: "a1"})
	}
	if err := queue.Close(ctx); err != nil {
		log.Fatal(err)
	}
	show(reported...)

	const chrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	if err := client.Here(ctx, duckfunnel.Presence{Account: "a1", UserAgent: chrome}); err != nil {
		log.Fatal(err)
	}
	if _, err := client.Send(ctx, duckfunnel.Event{ID: "signed_up:a2", Name: "signed_up", Account: "a2"}); err != nil {
		log.Fatal(err)
	}
	if err := client.Forget(ctx, duckfunnel.Person{Account: "a2"}); err != nil {
		log.Fatal(err)
	}
	var refused *duckfunnel.Error
	if err := client.Forget(ctx, duckfunnel.Person{Account: "a1", Install: "browser-1"}); !errors.As(err, &refused) {
		log.Fatalf("forgetting someone by two IDs: %v", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(refused); err != nil {
		log.Fatal(err)
	}
}

func show(results ...duckfunnel.Result) {
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}
