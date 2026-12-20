package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/google/uuid"
)

func TestUISprintIssueStatusText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		counts      model.ProjectIssueStatusCounts
		text, label string
	}{
		{model.ProjectIssueStatusCounts{}, "0 issues", "Top-level issues: 0 issues"},
		{model.ProjectIssueStatusCounts{Total: 1, Todo: 1}, "1 open", "Top-level issues: 1 open"},
		{model.ProjectIssueStatusCounts{Total: 11, Todo: 5, InProgress: 3, Done: 2, Closed: 1}, "8 open · 2 done · 1 closed", "Top-level issues: 8 open, 2 done, 1 closed"},
		{model.ProjectIssueStatusCounts{Total: 6, Done: 6}, "0 open · 6 done", "Top-level issues: 0 open, 6 done"},
		{model.ProjectIssueStatusCounts{Total: 2, Closed: 2}, "0 open · 2 closed", "Top-level issues: 0 open, 2 closed"},
		{model.ProjectIssueStatusCounts{Total: 3, InProgress: 2, Closed: 1}, "2 open · 1 closed", "Top-level issues: 2 open, 1 closed"},
	} {
		status := uiSprintIssueStatusOf(tt.counts)
		if status.Text() != tt.text || status.Label() != tt.label {
			t.Fatalf("%+v = %q / %q, want %q / %q", tt.counts, status.Text(), status.Label(), tt.text, tt.label)
		}
	}
}

// Every sprint header shows the same badge: the active sprint, each planned
// sprint and each completed one.
func TestUISprintIssueCountBadges(t *testing.T) {
	t.Parallel()

	project := model.Project{ID: uuid.New(), OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	for _, tt := range []struct {
		name   string
		counts model.ProjectIssueStatusCounts
		text   string
		label  string
	}{
		{name: "empty", text: "0 issues", label: "Top-level issues: 0 issues"},
		{name: "mixed", counts: model.ProjectIssueStatusCounts{Total: 11, Todo: 5, InProgress: 3, Done: 2, Closed: 1}, text: "8 open · 2 done · 1 closed", label: "Top-level issues: 8 open, 2 done, 1 closed"},
		{name: "nothing open", counts: model.ProjectIssueStatusCounts{Total: 8, Done: 6, Closed: 2}, text: "0 open · 6 done · 2 closed", label: "Top-level issues: 0 open, 6 done, 2 closed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			activeSprint := model.Sprint{ID: uuid.New(), ProjectID: project.ID, Ref: "sprint-1", Name: "Active Sprint"}
			plannedSprint := model.Sprint{ID: uuid.New(), ProjectID: project.ID, Ref: "sprint-2", Name: "Planned Sprint"}
			historySprint := model.Sprint{ID: uuid.New(), ProjectID: project.ID, Ref: "sprint-3", Name: "Historical Sprint"}
			bodies := map[string]string{
				"active": renderSprintCountTemplate(t, "project-panel-sprint", &uiProjectPanelData{
					Project:                 project,
					ActiveSprint:            &activeSprint,
					ActiveSprintIssueCounts: tt.counts,
				}),
				"planned": renderSprintCountTemplate(t, "project-panel-planned", &uiProjectPanelData{
					Project: project,
					PlannedSprints: []uiPlannedSprint{{
						Project:     project,
						Sprint:      plannedSprint,
						IssueCounts: tt.counts,
					}},
				}),
				"history": renderSprintCountTemplate(t, "project-panel-sprint-history", uiProjectSprintHistoryPageData{
					Project: project,
					Sprints: []model.Sprint{historySprint},
					StatusCounts: map[uuid.UUID]model.ProjectIssueStatusCounts{
						historySprint.ID: tt.counts,
					},
				}),
			}
			wantBadge := `<span data-sprint-issue-count title="` + tt.label + `" class="inline-flex shrink-0 items-center rounded-md border border-slate-200 px-2 py-0.5 text-xs font-medium leading-4 text-slate-500 tabular-nums dark:border-slate-700 dark:text-slate-400">` +
				`<span class="sr-only">` + tt.label + `</span><span aria-hidden="true">` + tt.text + `</span></span>`
			for state, body := range bodies {
				if !strings.Contains(body, wantBadge) {
					t.Fatalf("%s sprint missing %q: %s", state, wantBadge, body)
				}
				if strings.Contains(body, " Issues<") || strings.Contains(body, " Issue<") {
					t.Fatalf("%s sprint still shows a bare total: %s", state, body)
				}
			}
		})
	}
}

func renderSprintCountTemplate(t *testing.T, name string, data any) string {
	t.Helper()
	var buf bytes.Buffer
	if err := uiTemplates.ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("ExecuteTemplate %s: %v", name, err)
	}
	return buf.String()
}
