// Broker authenticates a fixed subset of GitHub reads. It never forwards
// request headers, arbitrary URLs, redirects, or credentials from the caller.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v88/github"
)

const repo = "temporal-interpreter-test"
const base = "https://api.github.com/repos/tbhb-dev/" + repo

var path = regexp.MustCompile("^/issues(/[1-9][0-9]{0,9})?$")

func proxy(client *http.Client, key string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:8092" || r.Method != "GET" || !path.MatchString(r.RequestURI) {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "GET", base+r.RequestURI, nil)
		if err != nil {
			http.Error(w, "invalid path", 400)
			return
		}
		res, err := client.Do(req)
		if err != nil {
			http.Error(w, "GitHub unavailable", 502)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			http.Error(w, "GitHub request failed", res.StatusCode)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		io.Copy(w, res.Body)
	})
}

func main() {
	id, err := strconv.ParseInt(os.Getenv("GITHUB_APP_ID"), 10, 64)
	if err != nil {
		log.Fatal("invalid GITHUB_APP_ID")
	}
	transport := &http.Transport{}
	app, err := ghinstallation.NewAppsTransportKeyFromFile(transport, id, os.Getenv("GITHUB_APP_PRIVATE_KEY_FILE"))
	if err != nil {
		log.Fatal("cannot load GitHub App key")
	}
	client := &http.Client{Transport: app, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(base + "/installation")
	if err != nil {
		log.Fatal("installation lookup failed")
	}
	var installation struct{ ID int64 }
	err = json.NewDecoder(res.Body).Decode(&installation)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || installation.ID == 0 {
		log.Fatalf("installation lookup: HTTP %d", res.StatusCode)
	}
	gh := ghinstallation.NewFromAppsTransport(app, installation.ID)
	read := "read"
	gh.InstallationTokenOptions = &github.InstallationTokenOptions{Repositories: []string{repo}, Permissions: &github.InstallationPermissions{Issues: &read}}
	client.Transport = gh
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		log.Fatal(err)
	}
	key := hex.EncodeToString(b[:])
	if err := os.MkdirAll(".local", 0700); err != nil {
		log.Fatal(err)
	}
	f, err := os.CreateTemp(".local", "broker-*")
	if err != nil {
		log.Fatal(err)
	}
	if _, err = fmt.Fprint(f, key); err != nil {
		log.Fatal(err)
	}
	if err = f.Close(); err != nil {
		log.Fatal(err)
	}
	if err = os.Rename(f.Name(), ".local/broker.key"); err != nil {
		log.Fatal(err)
	}
	log.Println("GitHub issue broker on 127.0.0.1:8092")
	srv := http.Server{Addr: "127.0.0.1:8092", Handler: proxy(client, key), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
