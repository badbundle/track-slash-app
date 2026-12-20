package server_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

var sprintCountBadge = regexp.MustCompile(`<span data-sprint-issue-count [^>]*><span class="sr-only">[^<]*</span><span aria-hidden="true">([^<]*)</span></span>`)

func sprintCountBadges(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	for _, match := range sprintCountBadge.FindAllStringSubmatch(body, -1) {
		out = append(out, match[1])
	}
	return out
}

// Sprint badges count a sprint's top-level issues as open, done and closed:
// the whole sprint whatever the board's filters, never its sub-issues, and
// private issues only for members.
func TestUISprintCountBadgesCountWhatTheReaderMaySee(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, e.projectID, model.ProjectAccessPublic); err != nil {
		t.Fatalf("UpdateProjectAccessMode: %v", err)
	}
	_, outsiderToken := e.mustUserToken(t, "badge-outsider")

	sprintWith := func(name string, issues ...struct {
		status  model.Status
		private bool
	}) (model.Sprint, []model.Issue) {
		t.Helper()
		sprint, err := e.store.CreateSprint(e.ctx, store.CreateSprintParams{ProjectID: e.projectID, Name: name})
		if err != nil {
			t.Fatalf("CreateSprint: %v", err)
		}
		var created []model.Issue
		for i, spec := range issues {
			issue, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: name + " issue", Private: spec.private})
			if err != nil {
				t.Fatalf("CreateIssue: %v", err)
			}
			if _, err := e.store.UpdateIssue(e.ctx, issue.ID, store.UpdateIssueParams{SprintID: &sprint.ID}); err != nil {
				t.Fatalf("assign %d: %v", i, err)
			}
			created = append(created, issue)
		}
		return sprint, created
	}
	finish := func(issue model.Issue, status model.Status) {
		t.Helper()
		params := store.UpdateIssueParams{Status: &status}
		if status == model.StatusClosed {
			reason := model.CloseReasonWontDo
			params.CloseReason = &reason
		}
		if _, err := e.store.UpdateIssue(e.ctx, issue.ID, params); err != nil {
			t.Fatalf("UpdateIssue %s: %v", status, err)
		}
	}
	type spec = struct {
		status  model.Status
		private bool
	}

	// The running sprint has nothing left to do.
	active, activeIssues := sprintWith("Wrapping up", spec{}, spec{})
	activeStatus := model.SprintStatusActive
	if _, err := e.store.UpdateSprint(e.ctx, active.ID, store.UpdateSprintParams{Status: &activeStatus}); err != nil {
		t.Fatalf("activate: %v", err)
	}
	finish(activeIssues[0], model.StatusDone)
	finish(activeIssues[1], model.StatusClosed)

	// The planned sprint is mixed, with a private issue and sub-issues.
	_, planned := sprintWith("Up next", spec{}, spec{}, spec{}, spec{}, spec{private: true})
	finish(planned[1], model.StatusInProgress)
	finish(planned[2], model.StatusDone)
	finish(planned[3], model.StatusClosed)
	for _, title := range []string{"first step", "second step"} {
		if _, err := e.store.CreateSubIssue(e.ctx, store.CreateSubIssueParams{ParentIssueID: planned[0].ID, Title: title}); err != nil {
			t.Fatalf("CreateSubIssue: %v", err)
		}
	}
	// An empty planned sprint.
	sprintWith("Someday")

	project := e.projectPath()
	for _, tt := range []struct {
		reader  string
		token   string
		board   string
		planned []string
	}{
		{"member", e.authToken, "0 open · 1 done · 1 closed", []string{"3 open · 1 done · 1 closed", "0 issues"}},
		{"outsider", outsiderToken, "0 open · 1 done · 1 closed", []string{"2 open · 1 done · 1 closed", "0 issues"}},
	} {
		// The board's header counts the whole sprint, even filtered to To do.
		for _, path := range []string{project + "/sprint", project + "/sprint?status=todo"} {
			if got := sprintCountBadges(t, e.uiGet(t, path, tt.token)); len(got) != 1 || got[0] != tt.board {
				t.Fatalf("%s board %s badges = %q, want %q", tt.reader, path, got, tt.board)
			}
		}
		body := e.uiGet(t, project+"/planned", tt.token)
		if got := sprintCountBadges(t, body); strings.Join(got, "|") != strings.Join(tt.planned, "|") {
			t.Fatalf("%s planned badges = %q, want %q", tt.reader, got, tt.planned)
		}
	}
}
