package main

import (
	"context"
	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"log"
)

func main() {
	s, err := runtime.Open(context.Background(), false)
	if err != nil {
		log.Fatal(err)
	}
	c, err := client.Dial(client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	w := worker.New(c, runtime.Queue, worker.Options{})
	w.RegisterWorkflow(runtime.Interpret)
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterWorkflow(runtime.Scoped)
	w.RegisterWorkflow(runtime.Partition)
	w.RegisterActivity(hierarchy.Eval)
	w.RegisterActivity(s.RecordPartition)
	w.RegisterWorkflow(runtime.PullOwner)
	w.RegisterWorkflow(runtime.PullRepair)
	w.RegisterWorkflow(runtime.DeliverRepair)
	w.RegisterActivity(s.EndDelivery)
	w.RegisterActivity(s.NextPull)
	w.RegisterActivity(s.CommitPull)
	w.RegisterActivity(s.PrepareRepair)
	w.RegisterActivity(s.BeginV2)
	w.RegisterActivity(s.CancelBeginV2)
	w.RegisterActivity(s.InvokeV2)
	w.RegisterActivity(s.Record)
	w.RegisterActivity(s.Execute)
	if err = w.Run(worker.InterruptCh()); err != nil {
		log.Fatal(err)
	}
}
