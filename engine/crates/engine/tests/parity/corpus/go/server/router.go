package server

import (
	"net/http"
	"strings"
	"sync"
)

// Middleware wraps a handler with extra behaviour such as logging or auth.
type Middleware func(http.Handler) http.Handler

// Router dispatches requests to handlers registered by method and path.
type Router struct {
	mu         sync.RWMutex
	routes     map[string]map[string]http.Handler
	middleware []Middleware
	notFound   http.Handler
}

// NewRouter returns an empty router that answers 404 for unknown paths.
func NewRouter() *Router {
	return &Router{
		routes:   make(map[string]map[string]http.Handler),
		notFound: http.NotFoundHandler(),
	}
}

// Handle registers a route handler for a method and a path.
func (r *Router) Handle(method, path string, h http.Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	method = strings.ToUpper(method)
	if r.routes[method] == nil {
		r.routes[method] = make(map[string]http.Handler)
	}
	r.routes[method][path] = h
}

// Use appends middleware applied to every route, outermost first.
func (r *Router) Use(m Middleware) {
	r.mu.Lock()
	r.middleware = append(r.middleware, m)
	r.mu.Unlock()
}

// ServeHTTP finds the handler for the request and runs it through the chain.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.RLock()
	h, ok := r.routes[req.Method][req.URL.Path]
	chain := r.middleware
	r.mu.RUnlock()
	if !ok {
		h = r.notFound
	}
	for i := len(chain) - 1; i >= 0; i-- {
		h = chain[i](h)
	}
	h.ServeHTTP(w, req)
}
