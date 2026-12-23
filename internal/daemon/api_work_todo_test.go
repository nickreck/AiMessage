//go:build integration

package daemon

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func todoByID(t *testing.T, w *workHarness, id string) TodoView {
	t.Helper()
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	w.want(200, "GET", "/v1/todos", nil, &list)
	for _, td := range list.Todos {
		if td.ID == id {
			return td
		}
	}
	t.Fatalf("no todo %s", id)
	return TodoView{}
}

func TestTodoLinkedToWorkFinishesWhenTheWorkCloses(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	id := d.Work.ID
	var td store.Todo
	w.want(200, "POST", "/v1/todos", store.Todo{Title: "speed up search"}, &td)
	wid := id
	w.want(200, "POST", "/v1/todos/"+td.ID, TodoChange{WorkID: &wid}, &td)
	if td.WorkID != id || td.Repo != w.repo {
		t.Fatalf("linking returns the work id and adopts its repo: %+v", td)
	}
	v := todoByID(t, w, td.ID)
	if v.WorkLink == nil || v.WorkLink.WorkID != id || v.WorkLink.Title != "Speed up search" || v.Done {
		t.Fatalf("%+v", v)
	}
	bad := "nope"
	w.want(400, "POST", "/v1/todos/"+td.ID, TodoChange{WorkID: &bad}, nil)

	w.want(200, "POST", "/v1/work/"+id+"/close", nil, nil)
	if v := todoByID(t, w, td.ID); !v.Done || v.DoneAt.IsZero() || v.WorkLink == nil || !v.WorkLink.Closed {
		t.Fatalf("closing the work finishes its to-do: %+v", v)
	}
}

func TestTodoLinkedToWorkStaysOpenWhenTheWorkIsCancelled(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	var td store.Todo
	w.want(200, "POST", "/v1/todos", store.Todo{Title: "try it", WorkID: d.Work.ID}, &td)
	w.want(200, "POST", "/v1/work/"+d.Work.ID+"/cancel", nil, nil)
	if v := todoByID(t, w, td.ID); v.Done {
		t.Fatalf("a cancelled work item did not happen: %+v", v)
	}
}
