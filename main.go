package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

type server struct {
	store *Store
	mu    sync.Mutex // serialise mutations: dstask IDs are assigned on load
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.Getenv("HOME")
	}
	defaultRepo := filepath.Join(home, ".dstask")

	repo := flag.String("repo", envOr("DSTASK_REPO", defaultRepo), "path to dstask git repo")
	host := flag.String("host", envOr("HOST", "localhost"), "host to bind")
	port := flag.String("port", envOr("PORT", "8080"), "port to bind")
	flag.Parse()

	if _, err := strconv.Atoi(*port); err != nil {
		log.Fatalf("invalid -port %q: %v", *port, err)
	}
	if info, err := os.Stat(*repo); err != nil || !info.IsDir() {
		log.Fatalf("repo %q not found: %v", *repo, err)
	}

	s := &server{store: NewStore(*repo)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /task/{id}", s.handleIndex)
	mux.HandleFunc("GET /settings", s.handleIndex)
	mux.HandleFunc("GET /api/tasks", s.handleListTasks)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleGetTask)
	mux.HandleFunc("GET /api/projects", s.handleProjects)
	mux.HandleFunc("GET /api/templates", s.handleTemplates)
	mux.HandleFunc("GET /api/templates/{uuid}", s.handleTemplate)
	mux.HandleFunc("POST /api/templates", s.handleCreateTemplate)
	mux.HandleFunc("PATCH /api/templates/{uuid}", s.handleUpdateTemplate)
	mux.HandleFunc("DELETE /api/templates/{uuid}", s.handleDeleteTemplate)
	mux.HandleFunc("POST /api/tasks", s.handleCreateTask)
	mux.HandleFunc("PATCH /api/tasks/{id}", s.handleUpdateTask)
	mux.HandleFunc("POST /api/tasks/{id}/done", s.handleDoneTask)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/sync", s.handleSync)

	addr := fmt.Sprintf("%s:%s", *host, *port)
	log.Printf("dstask-web serving repo %s on http://%s", *repo, addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
