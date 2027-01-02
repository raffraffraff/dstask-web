package main

import (
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/naggie/dstask"
)

//go:embed static/index.html
var staticFS embed.FS

type taskInput struct {
	Summary  *string    `json:"summary"`
	Notes    *string    `json:"notes"`
	Tags     *[]string  `json:"tags"`
	Project  *string    `json:"project"`
	Priority *string    `json:"priority"`
	Due      *time.Time `json:"due"`
	Status   *string    `json:"status"`
}

func (in *taskInput) validateCreate() error {
	if in.Summary == nil || strings.TrimSpace(*in.Summary) == "" {
		return badRequest("summary is required")
	}
	defaultPriority(&in.Priority)
	return validatePriority(in.Priority)
}

// apiError marks a client error (HTTP 400) as opposed to a server error
// (HTTP 500). Handlers return it via badRequest; writeErr distinguishes
// with errors.As.
type apiError struct{ msg string }

func (e *apiError) Error() string { return e.msg }

func badRequest(msg string) error { return &apiError{msg} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	if be, ok := errors.AsType[*apiError](err); ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": be.msg})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

// decodeJSON decodes a request body, capped at 1 MiB.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		return badRequest("invalid JSON body")
	}
	return nil
}

func strPtr(s string) *string { return new(s) }

// defaultPriority fills an unset priority with dstask's normal priority.
func defaultPriority(p **string) {
	if *p == nil || **p == "" {
		*p = new(dstask.PRIORITY_NORMAL)
	}
}

// validatePriority checks a supplied priority; nil means untouched.
func validatePriority(p *string) error {
	if p != nil && !dstask.IsValidPriority(*p) {
		return badRequest("invalid priority")
	}
	return nil
}

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

func (s *server) handleProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.Projects()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, projects)
}

func (s *server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	tpls, err := s.store.Templates()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tpls)
}

func (s *server) handleTemplate(w http.ResponseWriter, r *http.Request) {
	tpl, err := s.store.Template(r.PathValue("uuid"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tpl)
}

// templateInput is the Settings-page template form: a canonical name
// (shown in menus), a type slug stored as the 'type:<slug>' tag, a
// default priority and markdown notes. dstask remains the source of
// truth — these handlers only write template tasks via TaskSet.
type templateInput struct {
	Name     *string `json:"name"`
	Type     *string `json:"type"`
	Notes    *string `json:"notes"`
	Priority *string `json:"priority"`
}

func (in *templateInput) validateCreate() error {
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		return badRequest("name is required")
	}
	if in.Type == nil || strings.TrimSpace(*in.Type) == "" {
		return badRequest("type is required")
	}
	if err := validateTypeSlug(*in.Type); err != nil {
		return err
	}
	defaultPriority(&in.Priority)
	return validatePriority(in.Priority)
}

func validateTypeSlug(v string) error {
	if strings.ContainsAny(strings.TrimSpace(v), " \t\n,") {
		return badRequest("type must be a single word")
	}
	return nil
}

func (s *server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	var in templateInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := in.validateCreate(); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.store.CreateTemplate(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (s *server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	var in templateInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		writeErr(w, badRequest("name must not be empty"))
		return
	}
	if in.Type != nil {
		if err := validateTypeSlug(*in.Type); err != nil {
			writeErr(w, err)
			return
		}
	}
	if err := validatePriority(in.Priority); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.store.UpdateTemplate(r.PathValue("uuid"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.DeleteTemplate(r.PathValue("uuid")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.List(r.URL.Query().Get("includeResolved") == "true")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var in taskInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := in.validateCreate(); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var task dstask.Task
	var err error
	if tpl := r.URL.Query().Get("template"); tpl != "" {
		task, err = s.store.NewFromTemplate(tpl, in)
	} else {
		task, err = s.store.Create(in)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (s *server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	var in taskInput
	if err := decodeJSON(w, r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := validatePriority(in.Priority); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.store.Update(r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *server) handleDoneTask(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.store.Done(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	dirty, err := s.store.Dirty()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"dirty": dirty})
}

func (s *server) handleSync(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.Sync(); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"synced": true})
}
