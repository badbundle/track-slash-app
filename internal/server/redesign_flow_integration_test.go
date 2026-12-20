package server_test

import (
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

type flowChartPayload struct {
	Series []struct {
		Key    string     `json:"key"`
		Values []*float64 `json:"values"`
	} `json:"series"`
	Drill *struct {
		Path   string            `json:"path"`
		Series map[string]string `json:"series"`
		Dates  []string          `json:"dates"`
		Sprint string            `json:"sprint"`
	} `json:"drill"`
}

func flowChart(t *testing.T, body, id string) flowChartPayload {
	t.Helper()
	marker := `id="` + id + `" aria-labelledby="` + id + `-title" data-insight-chart="`
	start := strings.Index(body, marker)
	if start < 0 {
		t.Fatalf("chart %s missing", id)
	}
	rest := body[start+len(marker):]
	var payload flowChartPayload
	if err := json.Unmarshal([]byte(html.UnescapeString(rest[:strings.Index(rest, `"`)])), &payload); err != nil {
		t.Fatalf("chart %s data: %v", id, err)
	}
	return payload
}

var flowListCount = regexp.MustCompile(`</h2>\s*<span[^>]*>(\d+)</span>`)

func flowListTotal(t *testing.T, body string) int {
	t.Helper()
	match := flowListCount.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("drill-down count missing: %s", body)
	}
	n, _ := strconv.Atoi(match[1])
	return n
}

// One reader's path through the redesigned project views: search finds the
// work, Insights is a tab beside it, and the sprint board's chart opens the
// issues behind a point in a list that stays inside the project's Insights,
// with the same count and the project's search still in reach.
func TestUIRedesignFlowEndToEnd(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	project := e.projectPath()

	sprint := insightsActiveSprint(t, e, "Flow sprint")
	if _, err := e.pool.Exec(e.ctx, `
		UPDATE project_changelog_entries SET created_at = now() - interval '2 days'
		WHERE entity = 'sprint' AND entity_id = $1 AND op = 'update'
	`, sprint.ID); err != nil {
		t.Fatalf("backdate activation: %v", err)
	}
	sprintID := sprint.ID
	var issues []model.Issue
	for _, title := range []string{"zephyrine done issue", "zephyrine open issue"} {
		issue, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: title})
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

	// Search from the palette finds both of the sprint's issues.
	palette := e.uiGet(t, "/search/palette?q=zephyrine", e.authToken)
	for _, issue := range issues {
		if !strings.Contains(palette, issue.Identifier) {
			t.Fatalf("palette missing %s: %s", issue.Identifier, palette)
		}
	}

	// The sprint board shows its progress, Insights is a tab beside it, and
	// the board's chart knows how to open the issues behind each point.
	board := e.uiGet(t, project+"/sprint", e.authToken)
	if got := sprintProgressText(t, board); got != "1 of 2 done · 1 left · 2 added" {
		t.Fatalf("board progress = %q", got)
	}
	insightsTab := `href="` + project + `/insights" hx-get="` + project + `/insights/panel"`
	if !strings.Contains(board, insightsTab) {
		t.Fatalf("board has no Insights tab: %s", board)
	}
	chart := flowChart(t, board, "sprint-progress-chart")
	if chart.Drill == nil || chart.Drill.Path != project+"/insights/issues" || chart.Drill.Sprint != sprint.Ref ||
		len(chart.Drill.Dates) != len(chart.Series[0].Values) {
		t.Fatalf("board chart drill = %+v", chart.Drill)
	}

	// Each series' latest point opens a list with the same count, under the
	// Insights tab, with a way back to Insights as it opens (the active sprint
	// is its default, so Back names none) and the project's search still
	// scoped to the project.
	last := -1
	for i, value := range chart.Series[0].Values {
		if value != nil {
			last = i
		}
	}
	if last < 0 {
		t.Fatal("board chart has no points")
	}
	activeInsights := regexp.MustCompile(`href="` + regexp.QuoteMeta(project+"/insights") + `"[^>]*aria-current="page"`)
	for _, series := range chart.Series {
		statuses, ok := chart.Drill.Series[series.Key]
		if !ok {
			t.Fatalf("series %s has no drill-down", series.Key)
		}
		want := int(*series.Values[last])
		query := url.Values{"status": {statuses}, "as_of": {chart.Drill.Dates[last]}, "sprint": {chart.Drill.Sprint}}
		list := e.uiGet(t, chart.Drill.Path+"?"+query.Encode(), e.authToken)
		if got := flowListTotal(t, list); got != want {
			t.Fatalf("%s list total = %d, chart = %d", series.Key, got, want)
		}
		if !activeInsights.MatchString(list) {
			t.Fatalf("%s list does not mark the Insights tab: %s", series.Key, list)
		}
		if !strings.Contains(list, `href="`+project+`/insights" hx-get="`+project+`/insights/panel"`) || strings.Contains(list, project+`/insights?sprint=`) {
			t.Fatalf("%s list has no way back to Insights as it opens: %s", series.Key, list)
		}
		if !strings.Contains(list, `data-finder-scope="`) {
			t.Fatalf("%s list lost the project's search scope: %s", series.Key, list)
		}
		completed := strings.Contains(list, issues[0].Identifier)
		open := strings.Contains(list, issues[1].Identifier)
		if series.Key == "completed" && (!completed || open) || series.Key == "scope" && (!completed || !open) {
			t.Fatalf("%s list = done issue %v, open issue %v", series.Key, completed, open)
		}
	}
}
