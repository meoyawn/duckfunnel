// Sends events to the duckfunnel server at the address given, as the server client whose ID and secret follow: what
// the server's own tests run to see a Go program's events arrive. It prints what became of them, a line of JSON for
// Send and one for a Queue.
package main

import (
	"context"
	"encoding/json"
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
}

func show(results ...duckfunnel.Result) {
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}
