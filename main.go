package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	backend = "http://127.0.0.1:28080"
	dbPath  = "/vol1/@appshare/bark/bark.db"
	listen  = ":28081"
)

var client = &http.Client{Timeout: 15 * time.Second}

// read all valid device tokens:[REDACTED] db first (bark-server holds flock on the live file).
// keys with empty value are stale registrations (no APNs token) and are skipped.
func deviceTokens() ([]string, error) {
	src, err := os.Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "barkdb-*.db")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return nil, err
	}
	tmp.Close()

	db, err := bolt.Open(tmpPath, 0600, &bolt.Options{ReadOnly: true, Timeout: 3 * time.Second})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var keys []string
	err = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("device"))
		if b == nil {
			return fmt.Errorf("no device bucket")
		}
		return b.ForEach(func(k, v []byte) error {
			if len(v) > 0 {
				keys = append(keys, string(k))
			}
			return nil
		})
	})
	return keys, err
}

func pushOne(token, rest, query string) {
	url := fmt.Sprintf("%s/%s%s", backend, token, rest)
	if query != "" {
		url += "?" + query
	}
	resp, err := client.Get(url)
	if err != nil {
		log.Printf("push to %s... failed: %v", token[:8], err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func pushJSON(token string, payload map[string]interface{}) {
	payload["device_key"] = token
	body, _ := json.Marshal(payload)
	resp, err := client.Post(backend+"/push", "application/json", bytes.NewReader(body))
	if err != nil {
		log.Printf("push to %s... failed: %v", token[:8], err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func proxyPass(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequest(r.Method, backend+r.URL.RequestURI(), r.Body)
	req.Header = r.Header.Clone()
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func handler(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// pass-through endpoints
	if path == "/ping" || path == "/healthz" || strings.HasPrefix(path, "/register") {
		proxyPass(w, r)
		return
	}

	// POST /push (json or form)
	if path == "/push" && r.Method == http.MethodPost {
		ct := r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		tokens, err := deviceTokens()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if strings.Contains(ct, "application/json") {
			var payload map[string]interface{}
			if err := json.Unmarshal(body, &payload); err != nil {
				http.Error(w, "bad json", 400)
				return
			}
			delete(payload, "device_key")
			for _, t := range tokens {
				go pushJSON(t, payload)
			}
		} else {
			// form-encoded: rebroadcast with each device_key
			r.ParseForm()
			for _, t := range tokens {
				q := r.URL.Query()
				q.Set("device_key", t)
				go func(u string) {
					resp, err := client.Post(u, ct, bytes.NewReader(body))
					if err == nil {
						io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
					}
				}(backend + "/push?" + q.Encode())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":200,"message":"broadcast to %d devices"}`, len(tokens))
		return
	}

	// GET /:key/... path-style push -> broadcast
	segs := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 2)
	if len(segs) >= 1 && len(segs[0]) > 10 { // looks like a device key
		rest := ""
		if len(segs) == 2 {
			rest = "/" + segs[1]
		}
		tokens, err := deviceTokens()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		for _, t := range tokens {
			go pushOne(t, rest, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":200,"message":"broadcast to %d devices"}`, len(tokens))
		return
	}

	proxyPass(w, r)
}

func main() {
	http.HandleFunc("/", handler)
	log.Printf("bark broadcast proxy listening on %s, backend %s", listen, backend)
	log.Fatal(http.ListenAndServe(listen, nil))
}
