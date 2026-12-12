package server

import (
	"fmt"
	"net/http"
)

// Server serves the inventory API.
type Server struct {
	name  string
	count int
}

// Handler is anything that can serve a path.
type Handler interface {
	Serve(path string) error
}

// NewServer returns a server with the given name.
func NewServer(name string) *Server {
	return &Server{name: name}
}

// Handle answers one request.
func (s *Server) Handle(w http.ResponseWriter, r *http.Request) {
	s.count++
	fmt.Fprintf(w, "%s: %s (%d)\n", s.name, r.URL.Path, s.count)
}
