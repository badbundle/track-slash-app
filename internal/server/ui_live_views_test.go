package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
)

// An issue page follows its own issue, but keeps still while anything on it
// is open for editing or a notice a refresh would drop is showing.
func TestUIIssuePanelLiveRefresh(t *testing.T) {
	t.Parallel()
	project := model.Project{ID: uuid.New(), OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	issue := model.Issue{ID: uuid.New(), ProjectID: project.ID, OwnerUsername: "owner", ProjectKey: "TRACK", Number: 7, Identifier: "TRACK-7", Title: "Live", Status: model.StatusTodo, Priority: model.PriorityP2}
	panel := func(change func(*uiIssuePanelData)) *uiIssuePanelData {
		data := &uiIssuePanelData{Project: project, Issue: issue, CanWrite: true}
		if change != nil {
			change(data)
		}
		return data
	}
	render := func(data *uiIssuePanelData) string {
		t.Helper()
		var buf bytes.Buffer
		if err := uiTemplates.ExecuteTemplate(&buf, "issue-panel", data); err != nil {
			t.Fatalf("ExecuteTemplate: %v", err)
		}
		return buf.String()
	}
	body := render(panel(nil))
	for _, want := range []string{
		`<section data-live-refresh data-live-entities="issue comment issue_tag_link issue_attachment issue_link issue_context_link project_changelog"`,
		`data-live-issue-id="` + issue.ID.String() + `"`,
		`data-project-id="` + project.ID.String() + `"`,
		`data-refresh-url="` + uiIssuePanelPath(issue) + `?live=1"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("issue page missing %q: %s", want, body)
		}
	}
	if body := render(panel(func(d *uiIssuePanelData) { d.EditTitle = true })); strings.Contains(body, "data-live-refresh") {
		t.Fatalf("issue page followed changes while its title was edited: %s", body)
	}
	for name, change := range map[string]func(*uiIssuePanelData){
		"title":                func(d *uiIssuePanelData) { d.EditTitle = true },
		"description":          func(d *uiIssuePanelData) { d.EditDescription = true },
		"status":               func(d *uiIssuePanelData) { d.EditStatus = true },
		"pending close reason": func(d *uiIssuePanelData) { d.PendingCloseReason = true },
		"close reason":         func(d *uiIssuePanelData) { d.EditCloseReason = true },
		"priority":             func(d *uiIssuePanelData) { d.EditPriority = true },
		"worker":               func(d *uiIssuePanelData) { d.EditWorker = true },
		"due date":             func(d *uiIssuePanelData) { d.EditDueDate = true },
		"repeat":               func(d *uiIssuePanelData) { d.EditRepeat = true },
		"assignee":             func(d *uiIssuePanelData) { d.EditAssignee = true },
		"reporter":             func(d *uiIssuePanelData) { d.EditReporter = true },
		"sprint":               func(d *uiIssuePanelData) { d.EditSprint = true },
		"tags":                 func(d *uiIssuePanelData) { d.EditTags = true },
		"new sub-issue":        func(d *uiIssuePanelData) { d.AddSubIssue = true },
		"new link":             func(d *uiIssuePanelData) { d.AddLink = true },
		"link":                 func(d *uiIssuePanelData) { d.EditLinkID = uuid.New() },
		"comment":              func(d *uiIssuePanelData) { d.EditCommentID = uuid.New() },
		"delete notice":        func(d *uiIssuePanelData) { d.DeleteNotice = &uiIssueDeleteNotice{} },
	} {
		if panel(change).Live() {
			t.Errorf("%s: issue page is live", name)
		}
	}
}

// All and In progress follow the project's issues with the reader's filters.
func TestUIIssueListsLiveRefresh(t *testing.T) {
	t.Parallel()
	project := model.Project{ID: uuid.New(), OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	items := []uiIssueItem{{Issue: model.Issue{ID: uuid.New(), OwnerUsername: "owner", ProjectKey: "TRACK", Number: 1, Identifier: "TRACK-1", Title: "One", Status: model.StatusTodo, Priority: model.PriorityP2}, Project: project}}
	render := func(name string, data *uiProjectPanelData) string {
		t.Helper()
		var buf bytes.Buffer
		if err := uiTemplates.ExecuteTemplate(&buf, name, data); err != nil {
			t.Fatalf("ExecuteTemplate %s: %v", name, err)
		}
		return buf.String()
	}
	all := render("project-panel-all", &uiProjectPanelData{
		Project: project, AllIssues: items, AllIssuePage: uiProjectAllIssuePageData{Issues: items},
		LiveRefreshURL: uiProjectAllPanelPath(project, uiIssueListQuery{Statuses: []model.Status{model.StatusTodo}}),
	})
	for _, want := range []string{
		`<section data-live-refresh data-live-entities="issue issue_tag issue_tag_link sprint" data-project-id="` + project.ID.String() + `" data-refresh-url="/owner/projects/TRACK/all/panel?status=todo"`,
		`data-live-first-page="1"`,
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("All missing %q: %s", want, all)
		}
	}

	refresh := uiProjectProgressPath(project, model.CompletionWindowMonth, true)
	progress := &uiProjectPanelData{Project: project, Progress: &uiProjectProgressData{InProgress: items}, LiveRefreshURL: refresh}
	want := `<section data-live-refresh data-live-entities="issue issue_tag issue_tag_link" data-project-id="` + project.ID.String() + `" data-refresh-url="` + refresh + `"`
	if body := render("project-panel-progress", progress); !strings.Contains(body, want) {
		t.Fatalf("In progress missing %q: %s", want, body)
	}
	progress.ProgressNotice = "Sprints are turned off."
	if body := render("project-panel-progress", progress); strings.Contains(body, "data-live-refresh") {
		t.Fatalf("In progress would refresh its notice away: %s", body)
	}
}
