package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
)

func usage() {
	log.Fatal("flow finish-slugify REPAIR_ID HEAD_SHA --review-and-push | propose-slugify REPAIR_ID HEAD_SHA --codex-acp | verify SCENARIO [DEFINITION INPUT] | model SCENARIO DEFINITION INPUT | question ID EVENT.json | review ID CHANGE.json | selection ID EVENT.json | interrupt ID EVENT.json | validate FILE | save FILE | revisions | run REVISION INPUT.json [fixture|factory-acp|panel-acp|local-acp|agy-acp|codex-acp|claude-acp|codex|agy|claude] | list | show ID | approve ID STEP | reject ID STEP | cancel ID | steer ID PROMPT")
}
func file(path string) json.RawMessage {
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	return b
}
func main() {
	log.SetFlags(0)
	a := os.Args[1:]
	if len(a) == 0 {
		usage()
	}
	arg := func(i int) string {
		if i >= len(a) {
			usage()
		}
		return a[i]
	}
	path := "/runs"
	var body any
	switch a[0] {
	case "finish-slugify":
		if len(a) != 4 || a[3] != "--review-and-push" {
			usage()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 32*time.Minute)
		defer cancel()
		if err := finish(ctx, a[1], a[2]); err != nil {
			log.Fatal(err)
		}
		return
	case "propose-slugify":
		if len(a) != 4 || a[3] != "--codex-acp" {
			usage()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		store, err := runtime.Open(ctx, false)
		if err != nil {
			log.Fatal(err)
		}
		patch, err := store.ProposeSlugify(ctx, a[1], a[2])
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(patch)
		return
	case "question", "review", "selection", "interrupt":
		path += "/" + arg(1) + "/" + a[0]
		body = file(arg(2))
	case "verify", "model":
		raw := file(arg(1))
		switch len(a) {
		case 2:
			var fields map[string]json.RawMessage
			if err := engine.Decode(raw, &fields); err != nil {
				log.Fatal(err)
			}
			if fields["scenario"] == nil {
				raw = append(append([]byte(`{"scenario":`), raw...), '}')
			}
		case 4:
			var err error
			raw, err = json.Marshal(map[string]json.RawMessage{"definition": file(a[2]), "input": file(a[3]), "scenario": raw})
			if err != nil {
				log.Fatal(err)
			}
		default:
			usage()
		}
		var model *verify.Model
		if a[0] == "model" {
			model = &verify.Model{}
		}
		report, err := verify.CheckJSON(context.Background(), raw, model)
		if err != nil {
			log.Fatal(err)
		}
		if model != nil {
			if report.Incomplete != "" {
				log.Fatal(report.Incomplete)
			}
			fmt.Print(model.TLA())
			return
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			log.Fatal(err)
		}
		if report.Incomplete != "" || report.Violations > 0 {
			os.Exit(1)
		}
		return
	case "validate":
		path = "/validate"
		body = file(arg(1))
	case "save":
		path = "/revisions"
		body = file(arg(1))
	case "revisions":
		path = "/revisions"
	case "run":
		provider := "fixture"
		if len(a) > 3 {
			provider = a[3]
		}
		body = map[string]any{"revision": arg(1), "input": file(arg(2)), "provider": provider}
	case "list":
	case "show":
		path += "/" + arg(1)
	case "approve", "reject":
		step, err := strconv.Atoi(arg(2))
		if err != nil {
			usage()
		}
		path += "/" + arg(1) + "/decision"
		body = map[string]any{"step": step, "approved": a[0] == "approve"}
	case "cancel":
		path += "/" + arg(1) + "/cancel"
		body = struct{}{}
	case "steer":
		path += "/" + arg(1) + "/steer"
		body = map[string]string{"prompt": arg(2)}
	default:
		usage()
	}
	c := http.Client{Timeout: 15 * time.Second}
	url := "http://127.0.0.1:8090/api" + path
	var res *http.Response
	var err error
	if body == nil {
		res, err = c.Get(url)
	} else {
		b, e := json.Marshal(body)
		if e != nil {
			log.Fatal(e)
		}
		res, err = c.Post(url, "application/json", bytes.NewReader(b))
	}
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		log.Fatal(err)
	}
	if res.StatusCode >= 300 {
		log.Fatal(string(b))
	}
	fmt.Print(string(b))
}
