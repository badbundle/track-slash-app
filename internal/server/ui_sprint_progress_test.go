package server

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
)

func sprintProgressBurnup(points ...model.ProjectInsightFlowPoint) *model.ProjectInsightSprintBurnup {
	start := time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)
	return &model.ProjectInsightSprintBurnup{
		SprintID: uuid.New(),
		Ref:      "sprint-4",
		Name:     "Current",
		Status:   model.SprintStatusActive,
		Start:    start,
		End:      start.AddDate(0, 0, 5),
		Days:     5,
		Points:   points,
	}
}

func sprintProgressPoint(day, scope, started, completed int) model.ProjectInsightFlowPoint {
	start := time.Date(2026, 9, 14+day, 0, 0, 0, 0, time.UTC)
	return model.ProjectInsightFlowPoint{
		PeriodStart: start, PeriodEnd: start.AddDate(0, 0, 1),
		Scope: scope, Started: started, Completed: completed,
		Todo: scope - started, InProgress: started - completed, Done: completed,
	}
}

func TestUIBuildSprintProgressStates(t *testing.T) {
	t.Parallel()
	project := model.Project{OwnerUsername: "owner", Key: "TRACK"}
	if uiBuildSprintProgress(project, nil) != nil {
		t.Fatal("no active sprint should have no progress")
	}

	data := uiBuildSprintProgress(project, sprintProgressBurnup())
	if data.Summary != "Not started" || data.Chart != nil || data.Message != "The sprint has not started yet." ||
		data.InsightsHref != "/owner/projects/TRACK/insights?sprint=sprint-4" || data.InsightsHXGet != "/owner/projects/TRACK/insights/panel?sprint=sprint-4" {
		t.Fatalf("not started = %+v", data)
	}

	data = uiBuildSprintProgress(project, sprintProgressBurnup(sprintProgressPoint(0, 0, 0, 0), sprintProgressPoint(1, 0, 0, 0)))
	if data.Summary != "No issues" || data.Chart != nil || !strings.Contains(data.Message, "No issues are in this sprint yet") {
		t.Fatalf("no issues = %+v", data)
	}

	data = uiBuildSprintProgress(project, sprintProgressBurnup(sprintProgressPoint(0, 4, 1, 0)))
	if data.Summary != "0 of 4 done · 4 left" || data.Chart != nil || !strings.Contains(data.Message, "started today") {
		t.Fatalf("first day = %+v", data)
	}

	burnup := sprintProgressBurnup(sprintProgressPoint(0, 18, 4, 2), sprintProgressPoint(1, 20, 9, 6), sprintProgressPoint(2, 20, 14, 12))
	data = uiBuildSprintProgress(project, burnup)
	if data.Summary != "12 of 20 done · 8 left" || data.Message != "" || data.Chart == nil {
		t.Fatalf("without a scope change = %+v", data)
	}
	chart := data.Chart
	if !chart.Compact || chart.ID != "sprint-progress-chart" || chart.Title != "Sprint progress" || chart.Stats != nil || chart.Sprints != nil ||
		chart.SprintPicker != "" || len(chart.Lines) != 3 || len(chart.Table.Rows) != 3 || chart.Table.Rows[2].Cells[3] != "12" {
		t.Fatalf("compact chart = %+v", chart)
	}

	burnup.ScopeChange = &model.ProjectInsightSprintScopeChange{Committed: 18, Added: 3, Removed: 1}
	if got := uiBuildSprintProgress(project, burnup).Summary; got != "12 of 20 done · 8 left · 3 added · 1 removed" {
		t.Fatalf("with a scope change = %q", got)
	}
	burnup.ScopeChange = &model.ProjectInsightSprintScopeChange{Committed: 20}
	if got := uiBuildSprintProgress(project, burnup).Summary; got != "12 of 20 done · 8 left" {
		t.Fatalf("with an unchanged scope = %q", got)
	}

	end := time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)
	if uiSprintProgressNote(nil) != "" || uiSprintProgressNote(&model.Sprint{EndDate: &end}) != "" ||
		!strings.Contains(uiSprintProgressNote(&model.Sprint{}), "No end date") {
		t.Fatal("only a sprint without an end date gets a note")
	}
}

func TestUISprintPanelRendersProgress(t *testing.T) {
	t.Parallel()
	project := model.Project{OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	sprint := model.Sprint{ID: uuid.New(), Ref: "sprint-4", Name: "Current", Status: model.SprintStatusActive}
	burnup := sprintProgressBurnup(sprintProgressPoint(0, 18, 4, 2), sprintProgressPoint(1, 20, 14, 12))
	burnup.ScopeChange = &model.ProjectInsightSprintScopeChange{Committed: 18, Added: 3, Removed: 1}
	progress := uiBuildSprintProgress(project, burnup)
	progress.Note = uiSprintProgressNote(&sprint)
	render := func(data *uiProjectPanelData) string {
		t.Helper()
		var buf bytes.Buffer
		if err := uiTemplates.ExecuteTemplate(&buf, "project-panel-sprint", data); err != nil {
			t.Fatalf("ExecuteTemplate: %v", err)
		}
		return buf.String()
	}
	body := render(&uiProjectPanelData{Project: project, ActiveSprint: &sprint, SprintProgress: progress})
	for _, want := range []string{
		`<details id="sprint-progress" data-sprint-progress open`,
		`data-sprint-progress-summary class="min-w-0 font-medium tabular-nums text-slate-700 dark:text-slate-200">12 of 20 done · 8 left · 3 added · 1 removed</span>`,
		`data-sprint-progress-note`, "No end date",
		`<section id="sprint-progress-chart" aria-labelledby="sprint-progress-chart-title" data-insight-chart=`,
		`<h3 id="sprint-progress-chart-title" class="sr-only">Sprint progress</h3>`,
		`class="relative h-20 sm:h-24 touch-pan-y`,
		`<template data-insight-tooltip-row>`,
		`href="/owner/projects/TRACK/insights?sprint=sprint-4" hx-get="/owner/projects/TRACK/insights/panel?sprint=sprint-4"`,
		"Open in Insights", `aria-label="Open sprint in Insights"`, `ml-auto open:ml-0 open:basis-full`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("sprint progress missing %q: %s", want, body)
		}
	}
	// Compact means no card of its own inside the sprint card, and no header.
	if strings.Contains(body, `data-insight-kind="line" class="min-w-0 rounded-lg`) || strings.Contains(body, "<header") {
		t.Fatal("compact chart rendered its card or header")
	}
	if strings.Index(body, "data-sprint-progress") > strings.Index(body, `aria-label="Issue controls"`) {
		t.Fatal("sprint progress rendered below the board controls")
	}

	// A sprint being edited, and one with nothing to plot yet.
	if body := render(&uiProjectPanelData{Project: project, ActiveSprint: &sprint, SprintProgress: progress, ActiveSprintAction: "edit"}); strings.Contains(body, `<details id="sprint-progress"`) {
		t.Fatal("sprint progress rendered while editing the sprint")
	}
	empty := uiBuildSprintProgress(project, sprintProgressBurnup(sprintProgressPoint(0, 0, 0, 0)))
	body = render(&uiProjectPanelData{Project: project, ActiveSprint: &sprint, SprintProgress: empty})
	if !strings.Contains(body, `data-sprint-progress-message class="mt-2 text-sm text-slate-500 dark:text-slate-400">No issues are in this sprint yet.`) ||
		strings.Contains(body, "data-insight-chart") || strings.Contains(body, "data-insight-tooltip-row") {
		t.Fatalf("empty sprint progress = %s", body)
	}
	if body := render(&uiProjectPanelData{Project: project}); strings.Contains(body, "data-sprint-progress") || !strings.Contains(body, "No active sprint.") {
		t.Fatal("no active sprint rendered progress")
	}
}

func TestUIInsightThinTicks(t *testing.T) {
	t.Parallel()
	ticks := uiInsightThinTicks([]uiInsightTick{{Label: "a"}, {Label: "b"}, {Label: "c"}, {Label: "d"}, {Label: "e"}})
	for i, want := range []bool{false, true, false, true, false} {
		if ticks[i].Minor != want {
			t.Fatalf("tick %d minor = %v, want %v", i, ticks[i].Minor, want)
		}
	}
	few := uiInsightThinTicks([]uiInsightTick{{Label: "a"}, {Label: "b"}, {Label: "c"}})
	for i, tick := range few {
		if tick.Minor {
			t.Fatalf("three ticks all fit, but tick %d is minor", i)
		}
	}
	// Four ticks keep both ends: the second goes, the third stays.
	four := uiInsightThinTicks([]uiInsightTick{{}, {}, {}, {}})
	if four[0].Minor || !four[1].Minor || four[2].Minor || four[3].Minor {
		t.Fatalf("four ticks = %+v", four)
	}
}

// The board follows the project's changes, with the reader's filters, while
// nothing on it is being edited. A sprint being edited or an issue being
// added keeps its form as it is.
func TestUISprintPanelLiveRefresh(t *testing.T) {
	t.Parallel()
	projectID := uuid.New()
	project := model.Project{ID: projectID, OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	sprint := model.Sprint{ID: uuid.New(), Ref: "sprint-4", Name: "Current", Status: model.SprintStatusActive}
	refresh := uiProjectSprintPanelPath(project, uiIssueListQuery{Statuses: []model.Status{model.StatusTodo}})
	render := func(data *uiProjectPanelData) string {
		t.Helper()
		var buf bytes.Buffer
		if err := uiTemplates.ExecuteTemplate(&buf, "project-panel-sprint", data); err != nil {
			t.Fatalf("ExecuteTemplate: %v", err)
		}
		return buf.String()
	}
	live := `<section data-live-refresh data-live-entities="issue sprint issue_tag issue_tag_link sprint_attachment project" data-project-id="` +
		projectID.String() + `" data-refresh-url="/owner/projects/TRACK/sprint/panel?status=todo" class="py-6">`
	for name, data := range map[string]*uiProjectPanelData{
		"board":     {Project: project, ActiveSprint: &sprint, SprintRefreshURL: refresh},
		"no sprint": {Project: project, SprintRefreshURL: refresh},
	} {
		if body := render(data); !strings.Contains(body, live) {
			t.Fatalf("%s: live section missing %q: %s", name, live, body)
		}
	}
	for _, action := range []string{"edit", "add-issue", "error"} {
		body := render(&uiProjectPanelData{Project: project, ActiveSprint: &sprint, SprintRefreshURL: refresh, ActiveSprintAction: action})
		if strings.Contains(body, "data-live-refresh") {
			t.Fatalf("%s: board followed changes while a form was open", action)
		}
	}
}
