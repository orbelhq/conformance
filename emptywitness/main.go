// Command emptywitness is a witness that keeps no rule. Its server gives the same empty answer to every request. Its
// other commands do nothing, and say that all went well.
package main

import (
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		return
	}

	server := http.Server{
		Addr: "127.0.0.1:" + os.Getenv("PORT"),
		Handler: http.HandlerFunc(
			func(answer http.ResponseWriter, _ *http.Request) { answer.WriteHeader(http.StatusNoContent) },
		),
		ReadHeaderTimeout: time.Minute,
	}

	log.Fatal(server.ListenAndServe())
}
