package server_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

var sprintProgressSummary = regexp.MustCompile(`data-sprint-progress-summary[^>]*>([^<]*)</span>`)

func sprintProgressText(t *testing.T, body string) string {
	t.Helper()
	match := sprintProgressSummary.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("sprint progress summary missing: %s", body)
	}
	return match[1]
}

// The board's progress line and chart count what the Insights sprint
// burn-up counts, for the same sprint and viewer.
func TestUISprintBoardProgress(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	board := e.projectPath() + "/sprint"
	if body := e.uiGet(t, board, e.authToken); strings.Contains(body, "data-sprint-progress") {
		t.Fatal("a board without an active sprint rendered progress")
	}

	sprint := insightsActiveSprint(t, e, "Progress sprint")
	// Started two days ago, so the chart has whole days to draw.
	if _, err := e.pool.Exec(e.ctx, `
		UPDATE project_changelog_entries SET created_at = now() - interval '2 days'
		WHERE entity = 'sprint' AND entity_id = $1 AND op = 'update'
	`, sprint.ID); err != nil {
		t.Fatalf("backdate activation: %v", err)
	}
	body := e.uiGet(t, board, e.authToken)
	if got := sprintProgressText(t, body); got != "No issues" || !strings.Contains(body, "No issues are in this sprint yet.") || strings.Contains(body, `id="sprint-progress-chart"`) {
		t.Fatalf("empty sprint progress = %q", got)
	}

	// Two issues join the sprint after it started: one public that gets
	// done, one private that stays to do. A completed issue can't join a
	// sprint, so the first is finished after it joins.
	sprintID := sprint.ID
	var issues []model.Issue
	for _, params := range []store.CreateIssueParams{
		{ProjectID: e.projectID, Title: "progress done issue"},
		{ProjectID: e.projectID, Title: "progress private issue", Private: true},
	} {
		issue, err := e.store.CreateIssue(e.ctx, params)
		if err != nil {
			t.Fatalf("CreateIssue: %v", err)
		}
		if _, err := e.store.UpdateIssue(e.ctx, issue.ID, store.UpdateIssueParams{SprintID: &sprintID}); err != nil {
			t.Fatalf("assign sprint: %v", err)
		}
		issues = append(issues, issue)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE issues SET created_at = now() - interval '3 days' WHERE project_id = $1`, e.projectID); err != nil {
		t.Fatalf("backdate issues: %v", err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE sprint_issue_memberships SET added_at = now() - interval '30 minutes' WHERE sprint_id = $1`, sprintID); err != nil {
		t.Fatalf("backdate memberships: %v", err)
	}
	for _, status := range []model.Status{model.StatusInProgress, model.StatusDone} {
		if _, err := e.store.UpdateIssue(e.ctx, issues[0].ID, store.UpdateIssueParams{Status: &status}); err != nil {
			t.Fatalf("UpdateIssue %s: %v", status, err)
		}
	}

	insights := e.projectPath() + "/insights?sprint=" + sprint.Ref
	check := func(token, want string, scope, completed int) {
		t.Helper()
		body := e.uiGet(t, board, token)
		if got := sprintProgressText(t, body); got != want {
			t.Fatalf("progress = %q, want %q", got, want)
		}
		progress := insightChartJSON(t, body, "sprint-progress-chart")
		chart := insightChartJSON(t, e.uiGet(t, insights, token), "insight-sprint-burnup")
		for i, key := range []string{"scope", "started", "completed"} {
			boardValues, insightValues := progress.Series[i].Values, chart.Series[i].Values
			if progress.Series[i].Key != key || len(boardValues) != len(insightValues) {
				t.Fatalf("%s series = %d board points, %d insight points", key, len(boardValues), len(insightValues))
			}
			for j := range boardValues {
				if (boardValues[j] == nil) != (insightValues[j] == nil) || (boardValues[j] != nil && *boardValues[j] != *insightValues[j]) {
					t.Fatalf("%s[%d] = board %v, insights %v", key, j, boardValues[j], insightValues[j])
				}
			}
		}
		last := 0
		for j, value := range progress.Series[0].Values {
			if value != nil {
				last = j
			}
		}
		if int(*progress.Series[0].Values[last]) != scope || int(*progress.Series[2].Values[last]) != completed {
			t.Fatalf("latest board point = scope %v completed %v", *progress.Series[0].Values[last], *progress.Series[2].Values[last])
		}
	}
	check(e.authToken, "1 of 2 done · 1 left · 2 added", 2, 1)

	if _, err := e.store.UpdateProjectAccessMode(e.ctx, e.projectID, model.ProjectAccessPublic); err != nil {
		t.Fatalf("UpdateProjectAccessMode: %v", err)
	}
	check("", "1 of 1 done · 0 left · 1 added", 1, 1)

	// With sprints off the board becomes In progress: no chart, no placeholder.
	if _, err := e.store.CompleteSprint(e.ctx, sprintID); err != nil {
		t.Fatalf("CompleteSprint: %v", err)
	}
	if body := e.uiGet(t, board, e.authToken); strings.Contains(body, "data-sprint-progress") {
		t.Fatal("a board whose sprint is completed rendered progress")
	}
	if _, err := e.store.SetProjectSprintsEnabled(e.ctx, e.projectID, false); err != nil {
		t.Fatalf("SetProjectSprintsEnabled off: %v", err)
	}
	res := e.uiDoNoRedirect(t, http.MethodGet, e.projectPath()+"/progress", e.authToken, nil)
	progressBody := readBody(t, res)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || strings.Contains(progressBody, "data-sprint-progress") {
		t.Fatalf("progress view code = %d rendered sprint progress = %v", res.StatusCode, strings.Contains(progressBody, "data-sprint-progress"))
	}
}
