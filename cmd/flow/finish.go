package main

import (
	"context"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func finish(ctx context.Context, repair, head string) error {
	s, err := runtime.Open(ctx, false)
	if err != nil {
		return err
	}
	c, err := client.Dial(client.Options{})
	if err != nil {
		return err
	}
	defer c.Close()
	d, err := s.GrantDelivery(ctx, repair, head)
	if err != nil {
		return err
	}
	w := worker.New(c, "deliver-"+repair, worker.Options{})
	w.RegisterActivity(d)
	if err = w.Start(); err != nil {
		return err
	}
	defer w.Stop()
	last := ""
	for {
		var status, details, commit string
		err = s.DB.QueryRowContext(ctx, "SELECT status,details::text,coalesce(commit_sha,'') FROM pull_finishes WHERE repair_id=$1", repair).Scan(&status, &details, &commit)
		if err != nil {
			return err
		}
		if last != status+details {
			fmt.Println(status, commit, details)
			last = status + details
		}
		switch status {
		case "published", "ci_success":
			return nil
		case "blocked", "superseded", "ci_failure":
			return fmt.Errorf("delivery %s", status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
