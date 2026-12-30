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
	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
)

func usage() {
	log.Fatal("flow verify SCENARIO [DEFINITION INPUT] | validate FILE | save FILE | revisions | run REVISION INPUT.json [fixture|local-acp|agy-acp|codex-acp|claude-acp|codex|agy|claude] | list | show ID | approve ID STEP | reject ID STEP | cancel ID | steer ID PROMPT")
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
	case "verify":
		var req verify.Request
		decode := func(path string, dst any) {
			if err := engine.Decode(file(path), dst); err != nil {
				log.Fatalf("%s: %v", path, err)
			}
		}
		switch len(a) {
		case 2:
			var fields map[string]json.RawMessage
			decode(a[1], &fields)
			if fields["scenario"] != nil {
				decode(a[1], &req)
			} else {
				decode(a[1], &req.Scenario)
			}
		case 4:
			decode(a[1], &req.Scenario)
			decode(a[2], &req.Definition)
			decode(a[3], &req.Input)
		default:
			usage()
		}
		report, err := verify.Run(context.Background(), req)
		if err != nil {
			log.Fatal(err)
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
