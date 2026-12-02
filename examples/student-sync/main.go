// The example adapter serves synthetic student records on loopback.
package main

import (
	_ "embed"
	"log"
	"net/http"
	"time"
)

//go:embed students-v1.json
var fixture []byte

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /students", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	})
	server := &http.Server{Addr: "127.0.0.1:8095", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Serving synthetic students at http://%s/students", server.Addr)
	log.Fatal(server.ListenAndServe())
}
