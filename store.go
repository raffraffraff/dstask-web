package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/naggie/dstask"
)

// Store is a thin wrapper over dstask's on-disk YAML + git repo.
// Every operation loads a fresh TaskSet: the repo files are the source of
// truth, so changes made by the `dstask` CLI are picked up immediately,
// and vice versa. No commit is made on mutation — see Sync.
type Store struct{ repo string }

func NewStore(repo string) *Store { return &Store{repo: repo} }

// idsFile mirrors dstask.NewConfig: <repo>/.git/dstask/ids.bin
func (s *Store) idsFile() string { return filepath.Join(s.repo, ".git", "dstask", "ids.bin") }

func (s *Store) load(includeResolved bool) (*dstask.TaskSet, error) {
	return dstask.LoadTaskSet(s.repo, s.idsFile(), includeResolved)
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefTags(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

func derefTime(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}

// Projects derives project names from existing tasks (dstask has no
// project entity). Sorted alphabetically by dstask.GetProjects.
func (s *Store) Projects() ([]*dstask.Project, error) {
	ts, err := s.load(true)
	if err != nil {
		return nil, err
	}
	ts.UnHide()
	return ts.GetProjects(), nil
}

func (s *Store) List(includeResolved bool) ([]dstask.Task, error) {
	ts, err := s.load(includeResolved)
	if err != nil {
		return nil, err
	}
	// Only unhide when resolved tasks are requested (Kanban). The Projects
	// view should not surface hidden statuses such as templates.
	if includeResolved {
		ts.UnHide()
	}
	return ts.Tasks(), nil
}

// Templates returns every template task in the repo (status: template),
// so the UI can offer each one in the "+ New" dropdown. Any dstask template
// works — the web UI is agnostic about its shape.
func (s *Store) Templates() ([]dstask.Task, error) {
	ts, err := s.load(true)
	if err != nil {
		return nil, err
	}
	ts.UnHide()
	var out []dstask.Task
	for _, t := range ts.Tasks() {
		if t.Status == dstask.STATUS_TEMPLATE {
			out = append(out, t)
		}
	}
	return out, nil
}

// Template returns a single template task by UUID, so the UI can prefill
// the New dialog from the same source the CLI copies.
func (s *Store) Template(uuid string) (*dstask.Task, error) {
	tpls, err := s.Templates()
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(tpls, func(t dstask.Task) bool { return t.UUID == uuid }); i >= 0 {
		return &tpls[i], nil
	}
	return nil, fmt.Errorf("no template task %q found in %s", uuid, s.repo)
}

// typeTag returns the 'type:<slug>' tag for a template type, lowercased
// (dstask lowercases tags on save anyway).
func typeTag(t string) string { return "type:" + strings.ToLower(strings.TrimSpace(t)) }

// CreateTemplate writes a new status:template task to the repo, via
// TaskSet like every other mutation — no commit, dstask stays authoritative.
func (s *Store) CreateTemplate(in templateInput) (dstask.Task, error) {
	ts, err := s.load(true)
	if err != nil {
		return dstask.Task{}, err
	}
	task, err := ts.LoadTask(dstask.Task{
		WritePending: true,
		Status:       dstask.STATUS_TEMPLATE,
		Summary:      strings.TrimSpace(*in.Name),
		Notes:        derefStr(in.Notes),
		Tags:         []string{typeTag(*in.Type)},
		Priority:     derefStr(in.Priority),
		Created:      time.Now(),
	})
	if err != nil {
		return dstask.Task{}, err
	}
	if err := ts.SavePendingChanges(); err != nil {
		return dstask.Task{}, err
	}
	return task, nil
}

// UpdateTemplate edits a template in place. Only supplied fields change;
// changing the type replaces any existing type:* tag, other tags are kept.
func (s *Store) UpdateTemplate(uuid string, in templateInput) (dstask.Task, error) {
	ts, task, err := s.requireTemplate(uuid)
	if err != nil {
		return dstask.Task{}, err
	}
	if in.Name != nil {
		task.Summary = strings.TrimSpace(*in.Name)
	}
	if in.Notes != nil {
		task.Notes = *in.Notes
	}
	if in.Priority != nil {
		task.Priority = *in.Priority
	}
	if in.Type != nil {
		var tags []string
		for _, tag := range task.Tags {
			if !strings.HasPrefix(tag, "type:") {
				tags = append(tags, tag)
			}
		}
		tags = append(tags, typeTag(*in.Type))
		task.Tags = tags
	}
	task.WritePending = true
	if err := ts.UpdateTask(task); err != nil {
		return dstask.Task{}, err
	}
	if err := ts.SavePendingChanges(); err != nil {
		return dstask.Task{}, err
	}
	return task, nil
}

// requireTemplate loads a TaskSet and resolves uuid to a template task.
func (s *Store) requireTemplate(uuid string) (*dstask.TaskSet, dstask.Task, error) {
	ts, err := s.load(true)
	if err != nil {
		return nil, dstask.Task{}, err
	}
	task, err := findTask(ts, uuid)
	if err != nil || task.Status != dstask.STATUS_TEMPLATE {
		return nil, dstask.Task{}, fmt.Errorf("no template task %q", uuid)
	}
	return ts, task, nil
}

// DeleteTemplate removes a template task's file via dstask's Deleted
// marker (SavePendingChanges deletes it from its status directory).
func (s *Store) DeleteTemplate(uuid string) error {
	ts, task, err := s.requireTemplate(uuid)
	if err != nil {
		return err
	}
	task.Deleted = true
	task.WritePending = true
	if err := ts.UpdateTask(task); err != nil {
		return err
	}
	return ts.SavePendingChanges()
}

// NewFromTemplate creates a pending task from a template task in the repo
// (the same one `dstask add template:<id>` copies), so the template has a
// single source of truth. Unlike the CLI's template copy, it does not
// inherit the template's priority or project: the form's values win.
func (s *Store) NewFromTemplate(uuid string, in taskInput) (dstask.Task, error) {
	tpl, err := s.Template(uuid)
	if err != nil {
		return dstask.Task{}, err
	}
	in.Notes = new(tpl.Notes)
	// Inherit the template's tags, plus any the form added (first wins).
	in.Tags = new(unique(slices.Concat(tpl.Tags, derefTags(in.Tags))))
	return s.Create(in)
}

// unique drops duplicate strings, preserving first occurrence order.
func unique(ss []string) []string {
	seen := make(map[string]bool, len(ss))
	out := ss[:0]
	for _, v := range ss {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Store) Create(in taskInput) (dstask.Task, error) {
	ts, err := s.load(false)
	if err != nil {
		return dstask.Task{}, err
	}
	task, err := ts.LoadTask(dstask.Task{
		WritePending: true,
		Status:       dstask.STATUS_PENDING,
		Summary:      derefStr(in.Summary),
		Notes:        derefStr(in.Notes),
		Tags:         derefTags(in.Tags),
		Project:      derefStr(in.Project),
		Priority:     derefStr(in.Priority),
		Due:          derefTime(in.Due),
		Created:      time.Now(),
	})
	if err != nil {
		return dstask.Task{}, err
	}
	if err := ts.SavePendingChanges(); err != nil {
		return dstask.Task{}, err
	}
	return task, nil
}

// Get returns a single task by numeric ID or UUID (including resolved).
func (s *Store) Get(ref string) (dstask.Task, error) {
	ts, err := s.load(true)
	if err != nil {
		return dstask.Task{}, err
	}
	return findTask(ts, ref)
}

// findTask resolves a numeric ID (open tasks) or a UUID (any task, including
// resolved ones, which dstask clears of their numeric ID on completion).
func findTask(ts *dstask.TaskSet, ref string) (dstask.Task, error) {
	if id, err := strconv.Atoi(ref); err == nil {
		return ts.GetByID(id)
	}
	ts.UnHide()
	tasks := ts.Tasks()
	if i := slices.IndexFunc(tasks, func(t dstask.Task) bool { return t.UUID == ref }); i >= 0 {
		return tasks[i], nil
	}
	return dstask.Task{}, fmt.Errorf("no task with ref %q", ref)
}

// Update applies only the fields present in in (nil pointers = untouched).
func (s *Store) Update(ref string, in taskInput) (dstask.Task, error) {
	// Include resolved so tasks can be edited (or dragged) after completion.
	ts, err := s.load(true)
	if err != nil {
		return dstask.Task{}, err
	}
	task, err := findTask(ts, ref)
	if err != nil {
		return dstask.Task{}, err
	}
	if in.Summary != nil {
		task.Summary = *in.Summary
	}
	if in.Notes != nil {
		task.Notes = *in.Notes
	}
	if in.Tags != nil {
		task.Tags = *in.Tags
	}
	if in.Project != nil {
		task.Project = *in.Project
	}
	if in.Priority != nil {
		task.Priority = *in.Priority
	}
	if in.Due != nil {
		task.Due = *in.Due
	}
	if in.Status != nil && *in.Status != task.Status {
		if !dstask.IsValidStatus(*in.Status) {
			return dstask.Task{}, fmt.Errorf("invalid status %q", *in.Status)
		}
		if !dstask.IsValidStateTransition(task.Status, *in.Status) {
			return dstask.Task{}, fmt.Errorf("cannot move task from %s to %s", task.Status, *in.Status)
		}
		task.Status = *in.Status
		if *in.Status == dstask.STATUS_RESOLVED {
			task.Resolved = time.Now()
		}
	}
	task.WritePending = true
	if err := ts.UpdateTask(task); err != nil {
		return dstask.Task{}, err
	}
	if err := ts.SavePendingChanges(); err != nil {
		return dstask.Task{}, err
	}
	return task, nil
}

func (s *Store) Done(ref string) (dstask.Task, error) {
	return s.Update(ref, taskInput{Status: strPtr(dstask.STATUS_RESOLVED)})
}

// Dirty reports whether the repo has uncommitted changes.
func (s *Store) Dirty() (bool, error) {
	out, err := exec.Command("git", "-C", s.repo, "status", "--porcelain").Output()
	if err != nil {
		return false, fmt.Errorf("git status: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

// Sync commits pending changes. Deliberately does not pull/push:
// `dstask sync` remains the way to reconcile with a remote, and a failed
// push should never block a local commit.
func (s *Store) Sync() error {
	dirty, err := s.Dirty()
	if err != nil || !dirty {
		return err // nothing to commit; not an error
	}
	return dstask.GitCommit(s.repo, "dstask-web: sync changes")
}
