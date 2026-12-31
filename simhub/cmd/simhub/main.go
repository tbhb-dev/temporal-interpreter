package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/tbhb-dev/simhub"
)

//go:embed static
var files embed.FS

func read(src io.Reader, dest any) error {
	dec := json.NewDecoder(src)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}
	return nil
}
func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func lab(initial simhub.Scenario, start *simhub.Hub) http.Handler {
	var live atomic.Pointer[simhub.Hub]
	live.Store(start)
	mux := http.NewServeMux()
	assets, _ := fs.Sub(files, "static")
	mux.Handle("/", http.FileServer(http.FS(assets)))
	mux.HandleFunc("/repos/", func(w http.ResponseWriter, r *http.Request) { live.Load().ServeHTTP(w, r) })
	mux.HandleFunc("GET /_sim/scenario", func(w http.ResponseWriter, r *http.Request) { write(w, initial) })
	mux.HandleFunc("GET /_sim/live", func(w http.ResponseWriter, r *http.Request) { write(w, live.Load().Snapshot()) })
	mux.HandleFunc("GET /_sim/generate", func(w http.ResponseWriter, r *http.Request) {
		seed, err := strconv.ParseUint(r.URL.Query().Get("seed"), 10, 64)
		if err != nil {
			http.Error(w, "expected unsigned seed", 400)
			return
		}
		write(w, simhub.Generate(seed, 14))
	})
	mux.HandleFunc("POST /_sim/{command}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected JSON", 415)
			return
		}
		src := http.MaxBytesReader(w, r.Body, 1<<20)
		action := r.PathValue("command")
		if action == "drain" {
			write(w, live.Load().Drain())
			return
		}
		if action == "step" {
			var step simhub.Step
			if err := read(src, &step); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h := live.Load()
			if err := h.Apply(step); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			write(w, h.Snapshot())
			return
		}
		var sc simhub.Scenario
		if err := read(src, &sc); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if len(sc.Steps) > 500 {
			http.Error(w, "maximum 500 steps", 400)
			return
		}
		if action == "shrink" {
			if len(sc.Steps) > 64 {
				http.Error(w, "shrink at most 64 steps at a time", 400)
				return
			}
			shrunk, err := simhub.Shrink(sc, func(s simhub.Scenario) bool { return simhub.StaleGreen(s) != nil })
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			write(w, shrunk)
			return
		}
		h, err := simhub.Run(sc)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		switch action {
		case "live":
			live.Store(h)
		case "preview":
		default:
			http.NotFound(w, r)
			return
		}
		write(w, struct {
			simhub.Snapshot
			Finding *simhub.Finding `json:"finding"`
		}{h.Snapshot(), simhub.StaleGreen(sc)})
	})
	return mux
}

func main() {
	port := flag.Int("port", 9393, "loopback port")
	file := flag.String("file", "", "initial scenario JSON")
	seed := flag.Uint64("seed", 1, "first random seed")
	search := flag.Int("search", 0, "search N scenarios for stale green, print a minimized replay and exit")
	replay := flag.Bool("replay", false, "print final snapshot and exit")
	flag.Parse()
	if *search > 0 {
		for i := range *search {
			sc := simhub.Generate(*seed+uint64(i), 14)
			bad := func(s simhub.Scenario) bool { return simhub.StaleGreen(s) != nil }
			if !bad(sc) {
				continue
			}
			shrunk, err := simhub.Shrink(sc, bad)
			if err != nil {
				log.Fatal(err)
			}
			log.Printf("seed %d, %d steps reduced to %d", *seed+uint64(i), len(sc.Steps), len(shrunk.Steps))
			_ = json.NewEncoder(os.Stdout).Encode(shrunk)
			return
		}
		log.Fatal("no stale green found")
	}
	raw, err := files.ReadFile("static/late-green.json")
	if *file != "" {
		raw, err = os.ReadFile(*file)
	}
	if err != nil {
		log.Fatal(err)
	}
	var sc simhub.Scenario
	if err = read(bytes.NewReader(raw), &sc); err != nil {
		log.Fatal(err)
	}
	h, err := simhub.Run(sc)
	if err != nil {
		log.Fatal(err)
	}
	if *replay {
		_ = json.NewEncoder(os.Stdout).Encode(h.Snapshot())
		return
	}
	server := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *port), ReadHeaderTimeout: 5 * time.Second, Handler: lab(sc, h)}
	log.Printf("GitHub simulator on http://%s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
