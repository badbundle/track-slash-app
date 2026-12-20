package server

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
)

func TestUIParseInsightIssuesQuery(t *testing.T) {
	t.Parallel()
	query, err := uiParseInsightIssuesQuery(url.Values{
		"status":      {"done, TODO", "in_progress,,done"},
		"as_of":       {"2026-09-03"},
		"range":       {"2w"},
		"sprint":      {"sprint-3"},
		"view_sprint": {"sprint-1"},
		"offset":      {"50"},
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := uiInsightStatusParam(query.Statuses); got != "todo,in_progress,done" {
		t.Fatalf("statuses = %s, want workflow order without repeats", got)
	}
	if query.Day == nil || !query.Day.Equal(time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)) || query.Offset != 50 ||
		query.SprintNumber != 3 || query.View.Range != model.InsightRangeTwoWeeks || query.View.SprintNumber != 1 {
		t.Fatalf("query = %+v", query)
	}
	query, err = uiParseInsightIssuesQuery(url.Values{"status": {"closed"}})
	if err != nil || query.Day != nil || query.Offset != 0 || query.SprintNumber != 0 ||
		query.View != (projectInsightsQuery{Range: model.DefaultInsightRange}) {
		t.Fatalf("minimal query = %+v err %v", query, err)
	}
	for name, values := range map[string]url.Values{
		"no status":       {},
		"blank status":    {"status": {" , "}},
		"unknown status":  {"status": {"todo,blocked"}},
		"bad date":        {"status": {"todo"}, "as_of": {"14 Dec"}},
		"bad offset":      {"status": {"todo"}, "offset": {"x"}},
		"negative offset": {"status": {"todo"}, "offset": {"-1"}},
		"deep offset":     {"status": {"todo"}, "offset": {"10001"}},
		"bad range":       {"status": {"todo"}, "range": {"1y"}},
		"bad sprint":      {"status": {"todo"}, "sprint": {"three"}},
		"bad view sprint": {"status": {"todo"}, "view_sprint": {"sprint-0"}},
	} {
		if _, err := uiParseInsightIssuesQuery(values); err == nil {
			t.Fatalf("%s: parsed without error", name)
		}
	}
}

func TestUIInsightIssuesPathsAndTitles(t *testing.T) {
	t.Parallel()
	project := model.Project{OwnerUsername: "owner", Key: "TRACK"}
	scope := []model.Status{model.StatusTodo, model.StatusInProgress, model.StatusDone}
	view := uiInsightView{Range: model.InsightRangeTwoWeeks, SprintRef: "sprint-1"}
	if got := uiInsightIssuesPath(project, scope, "2026-09-03", view, "sprint-3", 50, true); got !=
		"/owner/projects/TRACK/insights/issues/panel?as_of=2026-09-03&offset=50&range=2w&sprint=sprint-3&status=todo%2Cin_progress%2Cdone&view_sprint=sprint-1" {
		t.Fatalf("full path = %s", got)
	}
	if got := uiInsightIssuesPath(project, []model.Status{model.StatusDone}, "", uiInsightView{Range: model.DefaultInsightRange}, "", 0, false); got !=
		"/owner/projects/TRACK/insights/issues?status=done" {
		t.Fatalf("minimal path = %s", got)
	}
	for _, tt := range []struct {
		statuses     []model.Status
		title, extra string
	}{
		{scope, "Scope", "To do, In progress or Done"},
		{[]model.Status{model.StatusInProgress, model.StatusDone}, "Started", "In progress or Done"},
		{[]model.Status{model.StatusClosed}, "Cancelled", "Closed"},
		{[]model.Status{model.StatusDone}, "Done", ""},
		{[]model.Status{model.StatusTodo, model.StatusClosed}, "To do or Closed", ""},
	} {
		title, extra := uiInsightStatusTitle(tt.statuses)
		if title != tt.title || extra != tt.extra {
			t.Fatalf("title(%v) = %q, %q; want %q, %q", tt.statuses, title, extra, tt.title, tt.extra)
		}
	}
	if got := uiInsightPointDay(model.ProjectInsightFlowPoint{PeriodEnd: time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)}); got != "2026-09-03" {
		t.Fatalf("midnight point day = %s", got)
	}
	if got := uiInsightPointDay(model.ProjectInsightFlowPoint{PeriodEnd: time.Date(2026, 9, 16, 15, 0, 0, 0, time.UTC)}); got != "2026-09-16" {
		t.Fatalf("current point day = %s", got)
	}
	if uiProjectTabView("insight-issues") != "insights" || uiProjectTabView("all") != "all" {
		t.Fatal("drill-down should sit under the Insights tab")
	}
	data := &uiInsightIssuesData{Project: project, Title: "Scope", Back: uiInsightIssuesLink{Href: "/back", HXGet: "/back/panel"}}
	crumbs := uiInsightIssuesBreadcrumb(data, true).Items
	if len(crumbs) != 5 || crumbs[1].Label != "@owner" || crumbs[3].Label != "Insights" || crumbs[3].Href != "/back" ||
		crumbs[3].HXGet != "/back/panel" || crumbs[4].Label != "Scope" || !crumbs[4].Current {
		t.Fatalf("breadcrumb = %+v", crumbs)
	}
}

func TestUIInsightIssuesInstant(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 16, 15, 0, 0, 0, time.UTC)
	day := func(d int) *time.Time { v := time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC); return &v }
	completed := time.Date(2026, 9, 10, 15, 30, 0, 0, time.UTC)
	done := &model.Sprint{CompletedAt: &completed}
	for name, tt := range map[string]struct {
		day                      *time.Time
		sprint                   *model.Sprint
		at                       time.Time
		historical, atCompletion bool
	}{
		"no day is now":                 {nil, nil, now, false, false},
		"today is now":                  {day(16), nil, now, false, false},
		"a future day is now":           {day(20), nil, now, false, false},
		"a past day ends at midnight":   {day(3), nil, time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC), true, false},
		"active sprint follows the day": {day(3), &model.Sprint{}, time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC), true, false},
		"before completion is the day":  {day(9), done, time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC), true, false},
		"completion day is completion":  {day(10), done, completed, true, true},
		"completed sprint now":          {nil, done, completed, true, true},
	} {
		at, historical, atCompletion := uiInsightIssuesInstant(tt.day, tt.sprint, now)
		if !at.Equal(tt.at) || historical != tt.historical || atCompletion != tt.atCompletion {
			t.Fatalf("%s: at %s historical %v completion %v", name, at, historical, atCompletion)
		}
	}
}

func TestUIInsightIssuesSummary(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		total, offset, shown int
		want                 string
	}{
		{0, 0, 0, "0 issues"},
		{1, 0, 1, "1 issue"},
		{12, 0, 12, "12 issues"},
		{120, 0, 50, "120 issues · showing 1–50"},
		{120, 100, 20, "120 issues · showing 101–120"},
		{120, 200, 0, "120 issues"},
	} {
		if got := uiInsightIssuesSummary(tt.total, tt.offset, tt.shown); got != tt.want {
			t.Fatalf("summary(%d, %d, %d) = %q, want %q", tt.total, tt.offset, tt.shown, got, tt.want)
		}
	}
}

// Burn-up, flow and sprint burn-up carry what a pinned tooltip needs to link
// each count, and their data tables link every non-zero count directly. Every
// link carries the sprint the reader picked, so Back keeps the picker; only
// the sprint chart's links also filter by it.
func TestUIBuildProjectInsightsDrillDowns(t *testing.T) {
	t.Parallel()
	project := model.Project{OwnerUsername: "owner", Key: "TRACK"}
	now := time.Date(2026, 9, 16, 15, 0, 0, 0, time.UTC)
	data := uiBuildProjectInsights(project, insightFixture(now), projectInsightsQuery{Range: model.InsightRangeTwoWeeks, SprintNumber: 3})

	var payload uiInsightChartJSON
	burnup := insightChartByID(t, data, "insight-burnup")
	if err := json.Unmarshal([]byte(burnup.Data), &payload); err != nil || payload.Drill == nil {
		t.Fatalf("burn-up drill = %+v err %v", payload.Drill, err)
	}
	drill := payload.Drill
	if drill.Path != "/owner/projects/TRACK/insights/issues" || drill.Range != "2w" || drill.Sprint != "" || drill.ViewSprint != "sprint-3" ||
		drill.Series["scope"] != "todo,in_progress,done" || drill.Series["started"] != "in_progress,done" || drill.Series["completed"] != "done" ||
		len(drill.Dates) != 14 || drill.Dates[0] != "2026-09-03" || drill.Dates[13] != "2026-09-16" {
		t.Fatalf("burn-up drill = %+v", drill)
	}
	first := burnup.Table.Rows[0]
	if len(first.Links) != 4 || first.Links[0] != nil || first.Links[1] == nil || first.Links[3] != nil {
		t.Fatalf("burn-up first row links = %+v (completed is 0, so unlinked)", first.Links)
	}
	if first.Links[1].Href != "/owner/projects/TRACK/insights/issues?as_of=2026-09-03&range=2w&status=todo%2Cin_progress%2Cdone&view_sprint=sprint-3" ||
		first.Links[1].HXGet != "/owner/projects/TRACK/insights/issues/panel?as_of=2026-09-03&range=2w&status=todo%2Cin_progress%2Cdone&view_sprint=sprint-3" {
		t.Fatalf("burn-up scope link = %+v", first.Links[1])
	}

	flow := insightChartByID(t, data, "insight-flow")
	payload = uiInsightChartJSON{}
	if err := json.Unmarshal([]byte(flow.Data), &payload); err != nil || payload.Drill == nil ||
		payload.Drill.Series["done"] != "done" || payload.Drill.Series["todo"] != "todo" || payload.Drill.Series["cancelled"] != "closed" ||
		payload.Drill.Sprint != "" || payload.Drill.ViewSprint != "sprint-3" {
		t.Fatalf("flow drill = %+v err %v", payload.Drill, err)
	}
	last := flow.Table.Rows[13]
	if len(last.Links) != 5 || last.Links[4] == nil || !strings.Contains(last.Links[4].Href, "status=closed") || !strings.Contains(last.Links[4].Href, "as_of=2026-09-16") {
		t.Fatalf("flow last row links = %+v", last.Links)
	}

	sprint := insightChartByID(t, data, "insight-sprint-burnup")
	payload = uiInsightChartJSON{}
	if err := json.Unmarshal([]byte(sprint.Data), &payload); err != nil || payload.Drill == nil || payload.Drill.Sprint != "sprint-3" ||
		payload.Drill.ViewSprint != "sprint-3" || len(payload.Drill.Dates) != 3 {
		t.Fatalf("sprint drill = %+v err %v", payload.Drill, err)
	}
	if row := sprint.Table.Rows[0]; len(row.Links) != 4 || row.Links[1] == nil || !strings.Contains(row.Links[1].Href, "&sprint=sprint-3") {
		t.Fatalf("sprint row links = %+v", row.Links)
	}

	// With the default sprint shown, links filter by it but name no picked
	// sprint, so Back to Insights does not offer Reset.
	defaults := uiBuildProjectInsights(project, insightFixture(now), projectInsightsQuery{Range: model.InsightRangeTwoWeeks})
	sprint = insightChartByID(t, defaults, "insight-sprint-burnup")
	payload = uiInsightChartJSON{}
	if err := json.Unmarshal([]byte(sprint.Data), &payload); err != nil || payload.Drill == nil || payload.Drill.Sprint != "sprint-3" ||
		payload.Drill.ViewSprint != "" {
		t.Fatalf("default sprint drill = %+v err %v", payload.Drill, err)
	}
	if row := sprint.Table.Rows[0]; row.Links[1] == nil || strings.Contains(row.Links[1].Href, "view_sprint") {
		t.Fatalf("default sprint row links = %+v", row.Links)
	}
	burnup = insightChartByID(t, defaults, "insight-burnup")
	if row := burnup.Table.Rows[0]; row.Links[1] == nil || strings.Contains(row.Links[1].Href, "sprint") {
		t.Fatalf("default burn-up row links = %+v", row.Links)
	}

	// Bars and the scatter have no drill-down: their counts are events, not
	// issues held at an instant, and the scatter already links each issue.
	for _, id := range []string{"insight-throughput", "insight-cycle-time", "insight-velocity"} {
		chart := insightChartByID(t, data, id)
		payload = uiInsightChartJSON{}
		if chart.Data != "" {
			if err := json.Unmarshal([]byte(chart.Data), &payload); err != nil || payload.Drill != nil {
				t.Fatalf("%s drill = %+v err %v", id, payload.Drill, err)
			}
		}
		for _, row := range chart.Table.Rows {
			if row.Links != nil {
				t.Fatalf("%s table row links = %+v", id, row.Links)
			}
		}
	}
}

func TestUIProjectPanelRendersInsightDrillDowns(t *testing.T) {
	t.Parallel()
	project := model.Project{ID: uuid.New(), OwnerUsername: "owner", Key: "TRACK", Name: "Track Slash"}
	now := time.Date(2026, 9, 16, 15, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := uiTemplates.ExecuteTemplate(&buf, "project-panel", uiProjectPanelData{
		Project:     project,
		View:        "insights",
		ProjectTabs: uiProjectTabs(project, "insights", nil),
		Insights:    uiBuildProjectInsights(project, insightFixture(now), projectInsightsQuery{Range: model.InsightRangeTwoWeeks}),
	}); err != nil {
		t.Fatalf("ExecuteTemplate insights: %v", err)
	}
	body := buf.String()
	for _, want := range []string{
		`<template data-insight-tooltip-link><a `,
		`<a href="/owner/projects/TRACK/insights/issues?as_of=2026-09-03&amp;range=2w&amp;status=todo%2Cin_progress%2Cdone" hx-get="/owner/projects/TRACK/insights/issues/panel?as_of=2026-09-03&amp;range=2w&amp;status=todo%2Cin_progress%2Cdone" hx-target="#main"`,
		`data-insight-table-link`,
		`Enter to pin it and list its issues.`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("insights view missing %q", want)
		}
	}

	sprint := model.Sprint{Number: 3, Name: "Current"}
	issue := model.Issue{OwnerUsername: "owner", ProjectKey: "TRACK", Number: 7, Identifier: "TRACK-7", Title: "Counted issue", Status: model.StatusDone}
	data := &uiInsightIssuesData{
		Project:    project,
		Title:      "Scope",
		StatusText: "To do, In progress or Done",
		When:       "As of the end of Thu, Sep 3, 2026 (UTC)",
		Historical: true,
		Sprint:     &sprint,
		SprintRef:  "sprint-3",
		Total:      51,
		Summary:    "51 issues · showing 1–50",
		Issues:     []uiIssueItem{{Issue: issue, Project: project}},
		Back:       uiInsightIssuesLink{Href: "/owner/projects/TRACK/insights?range=2w", HXGet: "/owner/projects/TRACK/insights/panel?range=2w"},
		Now:        &uiInsightIssuesLink{Href: "/now", HXGet: "/now/panel"},
		Next:       &uiInsightIssuesLink{Href: "/next", HXGet: "/next/panel"},
	}
	buf.Reset()
	if err := uiTemplates.ExecuteTemplate(&buf, "project-panel", uiProjectPanelData{
		Project:       project,
		View:          "insights",
		ProjectTabs:   uiProjectTabs(project, "insights", nil),
		InsightIssues: data,
	}); err != nil {
		t.Fatalf("ExecuteTemplate drill-down: %v", err)
	}
	body = buf.String()
	for _, want := range []string{
		`data-insight-issues`,
		`<a href="/owner/projects/TRACK/insights?range=2w" hx-get="/owner/projects/TRACK/insights/panel?range=2w" hx-target="#main" data-scroll-top hx-push-url="/owner/projects/TRACK/insights?range=2w" data-insight-issues-back`,
		`>Scope</h2>`,
		`>51</span>`,
		`sprint-3</span>`,
		`>Current</span>`,
		`As of the end of Thu, Sep 3, 2026 (UTC)</span> · To do, In progress or Done · sub-issues included, as in the chart`,
		`data-insight-issues-now`,
		`data-insight-issues-historical`,
		`Counted issue`,
		`data-insight-issues-summary>51 issues · showing 1–50<`,
		`href="/next"`,
		// The breadcrumb puts the list one step under Insights.
		`>Insights</a>`,
		`aria-current="page" class="min-w-0 truncate font-medium text-slate-600 dark:text-slate-300">Scope</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("drill-down missing %q", want)
		}
	}
	if strings.Contains(body, "data-project-insights") || strings.Contains(body, ">Previous<") {
		t.Fatal("drill-down rendered the charts or a Previous link on its first page")
	}

	data.Historical, data.Now, data.Next, data.Issues, data.Total, data.When = false, nil, nil, nil, 0, "Now"
	buf.Reset()
	if err := uiTemplates.ExecuteTemplate(&buf, "project-panel-insight-issues", data); err != nil {
		t.Fatalf("ExecuteTemplate empty drill-down: %v", err)
	}
	body = buf.String()
	if !strings.Contains(body, "No issues were counted at this point.") || strings.Contains(body, "data-insight-issues-historical") ||
		strings.Contains(body, "data-insight-issues-now") || strings.Contains(body, `aria-label="Pages"`) {
		t.Fatalf("empty drill-down = %s", body)
	}
	data.Total = 3
	data.Prev = &uiInsightIssuesLink{Href: "/prev", HXGet: "/prev/panel"}
	buf.Reset()
	if err := uiTemplates.ExecuteTemplate(&buf, "project-panel-insight-issues", data); err != nil {
		t.Fatalf("ExecuteTemplate past the end: %v", err)
	}
	if body = buf.String(); !strings.Contains(body, "No issues on this page.") || !strings.Contains(body, ">Previous<") {
		t.Fatalf("drill-down past the end = %s", body)
	}
}
