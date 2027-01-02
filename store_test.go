package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/naggie/dstask"
)

// fixtureRepo builds a minimal git-backed dstask repo in t.TempDir().
func fixtureRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.MkdirAll(filepath.Join(repo, "pending"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed one task the way dstask stores it: YAML body, status from the directory.
	seed := "summary: Seed task\nnotes: hello\ntags:\n- spike\nproject: demo\npriority: P1\ncreated: 2026-12-01T09:00:00Z\n"
	if err := os.WriteFile(filepath.Join(repo, "pending", "11111111-1111-4111-8111-111111111111.yml"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	// A template task, as dstask stores it: status from the directory.
	if err := os.MkdirAll(filepath.Join(repo, "template"), 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := "summary: Spike template\nnotes: Question:\\n- [ ] checklist item\ntags:\n- spike\npriority: P3\ncreated: 2026-12-01T09:00:00Z\n"
	if err := os.WriteFile(filepath.Join(repo, "template", "22222222-2222-4222-8222-222222222222.yml"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "seed")
	return repo
}

func TestCreateListUpdateDoneSync(t *testing.T) {
	s := NewStore(fixtureRepo(t))

	tasks, err := s.List(false)
	if err != nil || len(tasks) != 1 || tasks[0].Summary != "Seed task" {
		t.Fatalf("List: %v tasks=%+v", err, tasks)
	}

	summary, project, priority := "New task", "demo", "P1"
	created, err := s.Create(taskInput{Summary: &summary, Project: &project, Priority: &priority})
	if err != nil || created.ID == 0 {
		t.Fatalf("Create: %v %+v", err, created)
	}

	// Mutations are written to disk but not committed: dirty, CLI-visible.
	if dirty, err := s.Dirty(); err != nil || !dirty {
		t.Fatalf("Dirty after create: dirty=%v err=%v", dirty, err)
	}
	if tasks, _ := s.List(false); len(tasks) != 2 {
		t.Fatalf("expected 2 tasks after create, got %d", len(tasks))
	}

	notes := "edited notes"
	if _, err := s.Update(strconv.Itoa(created.ID), taskInput{Notes: &notes}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := s.Done(strconv.Itoa(created.ID)); err != nil {
		t.Fatalf("Done: %v", err)
	}
	if tasks, _ := s.List(false); len(tasks) != 1 {
		t.Fatalf("expected 1 open task after done, got %d", len(tasks))
	}

	if err := s.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if dirty, _ := s.Dirty(); dirty {
		t.Fatal("repo should be clean after Sync")
	}
	// Syncing a clean repo is a no-op, not an error.
	if err := s.Sync(); err != nil {
		t.Fatalf("Sync clean: %v", err)
	}
	_ = time.Now
}

func TestGetByIDAndUUID(t *testing.T) {
	s := NewStore(fixtureRepo(t))
	tasks, _ := s.List(false)
	byID, err := s.Get(strconv.Itoa(tasks[0].ID))
	if err != nil || byID.Summary != "Seed task" {
		t.Fatalf("Get by ID: %v %+v", err, byID)
	}
	byUUID, err := s.Get(tasks[0].UUID)
	if err != nil || byUUID.UUID != tasks[0].UUID {
		t.Fatalf("Get by UUID: %v %+v", err, byUUID)
	}
	if _, err := s.Get("no-such-task"); err == nil {
		t.Fatal("unknown ref should error")
	}
}

func TestTemplatesAndUncheckedChecklist(t *testing.T) {
	s := NewStore(fixtureRepo(t))
	tpls, err := s.Templates()
	if err != nil || len(tpls) != 1 || tpls[0].Summary != "Spike template" {
		t.Fatalf("Templates: %v %+v", err, tpls)
	}
	// Creating from a template copies notes/tags but not priority/project.
	summary, project, priority := "My spike", "demo", "P1"
	created, err := s.NewFromTemplate(tpls[0].UUID, taskInput{Summary: &summary, Project: &project, Priority: &priority})
	if err != nil || created.Notes == "" || created.Priority != "P1" || !contains(created.Tags, "spike") {
		t.Fatalf("NewFromTemplate: %v %+v", err, created)
	}
	// Resolving with an unchecked `- [ ]` must error (dstask's guardrail),
	// and the task must stay open.
	if _, err := s.Update(strconv.Itoa(created.ID), taskInput{Status: new("resolved")}); err == nil {
		t.Fatal("resolving task with unchecked checklist should error")
	}
	if tasks, _ := s.List(false); len(tasks) != 2 {
		t.Fatalf("expected 2 open tasks after rejected resolve, got %d", len(tasks))
	}
	if _, err := s.Template("no-such-uuid"); err == nil {
		t.Fatal("unknown template should error")
	}
}

func TestCreateUpdateDeleteTemplate(t *testing.T) {
	s := NewStore(fixtureRepo(t))
	name, typ, priority := "Incident", "incident", "P1"
	notes := "Impact:\n- [ ] notify"
	created, err := s.CreateTemplate(templateInput{Name: &name, Type: &typ, Notes: &notes, Priority: &priority})
	if err != nil || created.Status != dstask.STATUS_TEMPLATE || !contains(created.Tags, "type:incident") {
		t.Fatalf("CreateTemplate: %v %+v", err, created)
	}
	// A task made from it inherits the type tag.
	summary := "Outage"
	fromTpl, err := s.NewFromTemplate(created.UUID, taskInput{Summary: &summary, Priority: &priority})
	if err != nil || !contains(fromTpl.Tags, "type:incident") {
		t.Fatalf("NewFromTemplate type tag: %v %+v", err, fromTpl)
	}
	// Update: rename, retype, change notes/priority; type tag is replaced.
	name, typ, priority = "Problem", "problem", "P2"
	updated, err := s.UpdateTemplate(created.UUID, templateInput{Name: &name, Type: &typ, Priority: &priority})
	if err != nil || updated.Summary != "Problem" || !contains(updated.Tags, "type:problem") || contains(updated.Tags, "type:incident") {
		t.Fatalf("UpdateTemplate: %v %+v", err, updated)
	}
	if tpls, _ := s.Templates(); len(tpls) != 2 {
		t.Fatalf("expected 2 templates after create, got %d", len(tpls))
	}
	if err := s.DeleteTemplate(created.UUID); err != nil {
		t.Fatalf("DeleteTemplate: %v", err)
	}
	if tpls, _ := s.Templates(); len(tpls) != 1 || tpls[0].UUID == created.UUID {
		t.Fatalf("expected template gone after delete, got %+v", tpls)
	}
	if err := s.DeleteTemplate(created.UUID); err == nil {
		t.Fatal("deleting unknown template should error")
	}
}

func TestKanbanStatusTransitions(t *testing.T) {
	s := NewStore(fixtureRepo(t))
	tasks, _ := s.List(false)
	id := tasks[0].ID

	move := func(to string) error {
		_, err := s.Update(strconv.Itoa(id), taskInput{Status: new(to)})
		return err
	}
	if err := move("active"); err != nil {
		t.Fatalf("pending->active: %v", err)
	}
	if err := move("pending"); err == nil {
		t.Fatal("active->pending should be rejected")
	}
	if err := move("paused"); err != nil {
		t.Fatalf("active->paused: %v", err)
	}
	if err := move("active"); err != nil {
		t.Fatalf("paused->active: %v", err)
	}
	if err := move("resolved"); err != nil {
		t.Fatalf("active->resolved: %v", err)
	}
	// Resolved tasks must still be visible/editable via includeResolved.
	// (List(true) also unhides templates, so look up the seed by summary.)
	all, err := s.List(true)
	if err != nil {
		t.Fatalf("List resolved: %v", err)
	}
	var resolved *dstask.Task
	for i := range all {
		if all[i].Summary == "Seed task" {
			resolved = &all[i]
		}
	}
	if resolved == nil || resolved.Status != "resolved" {
		t.Fatalf("List resolved: seed not resolved in %+v", all)
	}
	// Resolved tasks lose their numeric ID; editing by UUID must still work
	// (this is how the UI drops the 'ready' tag after completion).
	ready := true
	if _, err := s.Update(resolved.UUID, taskInput{Tags: &[]string{"completed"}}); err != nil {
		t.Fatalf("Update resolved by UUID: %v", err)
	}
	_ = ready
}
