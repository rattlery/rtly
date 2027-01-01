package fetchtest

import (
	"net/http"
	"net/http/httptest"
)

// Below every system's ephemeral ports: a closed server's port can go to the next test's server.
const (
	Refused      = "http://127.0.0.1:1"
	RefusedFiles = "http://127.0.0.1:2"
)

// Down drops every later request unanswered and keeps the port until the test ends.
func Down(srv *httptest.Server) {
	srv.Config.SetKeepAlivesEnabled(false)
	srv.CloseClientConnections()
	srv.Config.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
}
