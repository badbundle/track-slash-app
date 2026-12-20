package store_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

// A sprint's live counts take its top-level issues by status: never its
// sub-issues, never deleted issues, private issues only for members, and
// nothing from another project.
func TestCountSprintIssuesByStatus(t *testing.T) {
	t.Parallel()
	env := newSprintsEnv(t)
	sprint := mustCreateSprint(t, env, "Counted", date(2026, time.June, 1), date(2026, time.June, 14))
	empty := mustCreateSprint(t, env, "Empty", date(2026, time.June, 15), date(2026, time.June, 28))

	add := func(title string, status model.Status, private bool) model.Issue {
		t.Helper()
		issue, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: title, Private: private})
		if err != nil {
			t.Fatalf("CreateIssue %s: %v", title, err)
		}
		if _, err := env.store.UpdateIssue(env.ctx, issue.ID, store.UpdateIssueParams{SprintID: &sprint.ID}); err != nil {
			t.Fatalf("assign %s: %v", title, err)
		}
		if status != model.StatusTodo {
			setIssueStatus(t, env, issue.ID, status)
		}
		return issue
	}
	parent := add("todo", model.StatusTodo, false)
	add("in progress", model.StatusInProgress, false)
	add("done", model.StatusDone, false)
	add("closed", model.StatusClosed, false)
	add("private done", model.StatusDone, true)
	deleted := add("deleted", model.StatusTodo, false)
	if err := env.store.DeleteIssue(env.ctx, deleted.ID); err != nil {
		t.Fatalf("DeleteIssue: %v", err)
	}
	for _, title := range []string{"step one", "step two"} {
		if _, err := env.store.CreateSubIssue(env.ctx, store.CreateSubIssueParams{ParentIssueID: parent.ID, Title: title}); err != nil {
			t.Fatalf("CreateSubIssue: %v", err)
		}
	}
	// An issue in no sprint is no sprint's.
	if _, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: "backlog"}); err != nil {
		t.Fatalf("CreateIssue backlog: %v", err)
	}

	for _, tt := range []struct {
		includePrivate bool
		want           model.ProjectIssueStatusCounts
	}{
		{true, model.ProjectIssueStatusCounts{Total: 5, Todo: 1, InProgress: 1, Done: 2, Closed: 1}},
		{false, model.ProjectIssueStatusCounts{Total: 4, Todo: 1, InProgress: 1, Done: 1, Closed: 1}},
	} {
		counts, err := env.store.CountSprintIssuesByStatus(env.ctx, store.CountSprintIssuesByStatusParams{
			ProjectID:      env.projectID,
			SprintIDs:      []uuid.UUID{sprint.ID, empty.ID, uuid.New()},
			IncludePrivate: tt.includePrivate,
		})
		if err != nil {
			t.Fatalf("CountSprintIssuesByStatus private=%t: %v", tt.includePrivate, err)
		}
		if len(counts) != 1 || counts[sprint.ID] != tt.want {
			t.Fatalf("private=%t counts = %+v, want only %+v", tt.includePrivate, counts, tt.want)
		}
	}

	if counts, err := env.store.CountSprintIssuesByStatus(env.ctx, store.CountSprintIssuesByStatusParams{ProjectID: env.projectID}); err != nil || len(counts) != 0 {
		t.Fatalf("no sprints = %+v, %v", counts, err)
	}
	if counts, err := env.store.CountSprintIssuesByStatus(env.ctx, store.CountSprintIssuesByStatusParams{
		ProjectID: uuid.New(), SprintIDs: []uuid.UUID{sprint.ID}, IncludePrivate: true,
	}); err != nil || len(counts) != 0 {
		t.Fatalf("another project = %+v, %v", counts, err)
	}
}
