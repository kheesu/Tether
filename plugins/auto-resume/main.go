// Command auto-resume is a Tether plugin service: when a session's turn
// fails on the agent account's usage limit, it sends the session a message
// once the limit resets.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/plugin"
)

const (
	reconnectMin = time.Second
	reconnectMax = 30 * time.Second
	sendTimeout  = 30 * time.Second
)

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	message := os.Getenv("AUTO_RESUME_MESSAGE")
	if message == "" {
		return errors.New("AUTO_RESUME_MESSAGE is empty")
	}
	delay, err := seconds("AUTO_RESUME_DELAY_SECONDS", 1)
	if err != nil {
		return err
	}
	retry, err := seconds("AUTO_RESUME_RETRY_MINUTES", 60)
	if err != nil {
		return err
	}
	client, err := plugin.Connect()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sessions := nodev1connect.NewSessionServiceClient(client)
	events := nodev1connect.NewEventServiceClient(client)
	sched := newScheduler(delay, retry, func(name string) {
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		_, err := sessions.SendMessage(ctx, &nodev1.SendMessageRequest{Session: name, Text: message, Mode: nodev1.SendMode_SEND_MODE_QUEUE})
		if err != nil {
			log.Printf("resume %s: %v", name, err)
			return
		}
		log.Printf("resumed %s", name)
	})

	wait := reconnectMin
	for {
		began := time.Now()
		err := follow(ctx, sessions, events, sched)
		if ctx.Err() != nil {
			return nil
		}
		log.Printf("event stream ended: %v", err)
		if time.Since(began) > reconnectMax {
			wait = reconnectMin
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = min(wait*2, reconnectMax)
	}
}

// follow watches the node's events, starting from the sessions listed once
// the stream said hello, and hands their changes to sched.
func follow(ctx context.Context, sessions nodev1connect.SessionServiceClient, events nodev1connect.EventServiceClient, sched *scheduler) error {
	stream, err := events.Watch(ctx, &nodev1.WatchRequest{})
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		msg, err := stream.Receive()
		if err != nil {
			return err
		}
		switch ev := msg.Event.Kind.(type) {
		case *nodev1.Event_Hello:
			list, err := sessions.ListSessions(ctx, &nodev1.ListSessionsRequest{})
			if err != nil {
				return err
			}
			sched.sync(list.Sessions)
		case *nodev1.Event_Session:
			sched.observe(ev.Session.Session)
		case *nodev1.Event_SessionRemoved:
			sched.remove(ev.SessionRemoved.Name)
		}
	}
}

// seconds reads a whole number from env, in units of unit seconds.
func seconds(env string, unit int) (time.Duration, error) {
	n, err := strconv.Atoi(os.Getenv(env))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q: want a whole number, 0 or more", env, os.Getenv(env))
	}
	return time.Duration(n*unit) * time.Second, nil
}
