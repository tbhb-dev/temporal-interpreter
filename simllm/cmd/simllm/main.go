package main

import (
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/tbhb-dev/simllm"
)

func main() {
	port := flag.String("port", "9394", "loopback port")
	file := flag.String("script", "", "JSON file with reply rules")
	text := flag.String("text", "OFFLINE_SIM_OK", "constant response when no script is supplied")
	flag.Parse()
	rules := []simllm.Rule{{RepeatLast: true, Replies: []simllm.Reply{{Text: *text}}}}
	if *file != "" {
		f, err := os.Open(*file)
		if err != nil {
			log.Fatal(err)
		}
		dec := json.NewDecoder(f)
		dec.DisallowUnknownFields()
		if err = dec.Decode(&rules); err != nil {
			log.Fatal(err)
		}
		if dec.Decode(new(any)) != io.EOF {
			log.Fatal("expected one JSON array")
		}
		f.Close()
	}
	s, err := simllm.New(rules)
	if err != nil {
		log.Fatal(err)
	}
	srv := http.Server{Addr: "127.0.0.1:" + *port, Handler: s, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Model simulator on http://%s", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}
