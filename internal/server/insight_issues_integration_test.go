package server_test

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

var insightIssuesCount = regexp.MustCompile(`>Scope</h2>\s*<span[^>]*>(\d+)</span>`)

// insightIssuesTotal reads the count badge of a Scope drill-down.
func insightIssuesTotal(t *testing.T, body string) int {
	t.Helper()
	match := insightIssuesCount.FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("drill-down count missing: %s", body)
	}
	n, _ := strconv.Atoi(match[1])
	return n
}

func insightLatest(t *testing.T, chart insightChartPayload, key string) int {
	t.Helper()
	for _, series := range chart.Series {
		if series.Key != key {
			continue
		}
		for i := len(series.Values) - 1; i >= 0; i-- {
			if series.Values[i] != nil {
				return int(*series.Values[i])
			}
		}
	}
	t.Fatalf("series %s has no value", key)
	return 0
}

// A drill-down lists exactly the issues its chart point counted, for each
// reader: members see private issues in both, the public sees neither.
func TestUIInsightIssuesDrillDown(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	done := insightsDoneIssue(t, e, "drill done issue")
	private, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: "drill private issue", Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private: %v", err)
	}
	if _, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: "drill open issue"}); err != nil {
		t.Fatalf("CreateIssue open: %v", err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE issues SET created_at = now() - interval '3 hours' WHERE project_id = $1`, e.projectID); err != nil {
		t.Fatalf("backdate issues: %v", err)
	}
	insights := e.projectPath() + "/insights"
	scope := insights + "/issues?status=todo,in_progress,done"

	chart := insightChartJSON(t, e.uiGet(t, insights, e.authToken), "insight-burnup")
	body := e.uiGet(t, scope, e.authToken)
	if got, want := insightIssuesTotal(t, body), insightLatest(t, chart, "scope"); got != want || got != 3 {
		t.Fatalf("member drill-down total = %d, chart scope = %d, want 3", got, want)
	}
	for _, want := range []string{
		"data-insight-issues", "drill done issue", private.Identifier, "drill open issue",
		`<span class="font-medium text-slate-700 dark:text-slate-200">Now</span>`,
		`href="` + insights + `" hx-get="` + insights + `/panel" hx-target="#main" data-scroll-top hx-push-url="` + insights + `" data-insight-issues-back`,
		`aria-current="page"`, ">Insights</a>",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("drill-down missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "data-insight-issues-now") || strings.Contains(body, "data-insight-issues-historical") {
		t.Fatal("a drill-down measured now offered a way back to now")
	}

	// The panel twin renders the project panel alone.
	panel := e.uiGet(t, insights+"/issues/panel?status=done&range=2w", e.authToken)
	if !strings.Contains(panel, "data-insight-issues") || !strings.Contains(panel, done.Identifier) || strings.Contains(panel, "<html") ||
		strings.Contains(panel, "drill open issue") || !strings.Contains(panel, `href="`+insights+`?range=2w"`) {
		t.Fatalf("drill-down panel = %s", panel)
	}

	// Two days back, nothing existed yet; the page says when it measured
	// and links to the same issues now.
	day := time.Now().UTC().AddDate(0, 0, -2).Format("2006-01-02")
	body = e.uiGet(t, scope+"&as_of="+day, e.authToken)
	if insightIssuesTotal(t, body) != 0 {
		t.Fatalf("historical drill-down counted issues: %s", body)
	}
	for _, want := range []string{"As of the end of ", "data-insight-issues-now", `href="` + e.projectPath() + `/insights/issues?status=todo%2Cin_progress%2Cdone"`, "data-insight-issues-historical", "No issues were counted at this point."} {
		if !strings.Contains(body, want) {
			t.Fatalf("historical drill-down missing %q: %s", want, body)
		}
	}

	// A sprint drill-down counts only the sprint's members. A completed
	// issue cannot join a sprint, so the open private issue does.
	sprint := insightsActiveSprint(t, e, "Drill sprint")
	sprintID := sprint.ID
	if _, err := e.store.UpdateIssue(e.ctx, private.ID, store.UpdateIssueParams{SprintID: &sprintID}); err != nil {
		t.Fatalf("assign sprint: %v", err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE sprint_issue_memberships SET added_at = now() - interval '1 minute' WHERE sprint_id = $1`, sprintID); err != nil {
		t.Fatalf("backdate membership: %v", err)
	}
	// Drilling into the default sprint's chart filters by the sprint, but Back
	// names no sprint, so Insights comes back as the reader left it, without
	// Reset.
	back := `href="` + insights + `" hx-get="` + insights + `/panel" hx-target="#main" data-scroll-top hx-push-url="` + insights + `" data-insight-issues-back`
	body = e.uiGet(t, scope+"&sprint="+sprint.Ref, e.authToken)
	if insightIssuesTotal(t, body) != 1 || !strings.Contains(body, private.Identifier) || strings.Contains(body, done.Identifier) || strings.Contains(body, "drill open issue") ||
		!strings.Contains(body, sprint.Ref+"</span>") || !strings.Contains(body, back) || strings.Contains(body, insights+"?sprint=") {
		t.Fatalf("sprint drill-down = %s", body)
	}
	// With a sprint picked, every chart's links carry it, and Back returns to
	// it: the sprint chart's list is filtered by it, the burn-up's is not.
	picked := insights + "?sprint=" + sprint.Ref
	if drill := insightChartJSON(t, e.uiGet(t, picked, e.authToken), "insight-burnup").Drill; drill == nil || drill.Sprint != "" || drill.ViewSprint != sprint.Ref {
		t.Fatalf("burn-up drill with a picked sprint = %+v", drill)
	}
	if drill := insightChartJSON(t, e.uiGet(t, picked, e.authToken), "insight-sprint-burnup").Drill; drill == nil || drill.Sprint != sprint.Ref || drill.ViewSprint != sprint.Ref {
		t.Fatalf("sprint drill with a picked sprint = %+v", drill)
	}
	pickedBack := `href="` + picked + `" hx-get="` + insights + `/panel?sprint=` + sprint.Ref + `"`
	body = e.uiGet(t, scope+"&sprint="+sprint.Ref+"&view_sprint="+sprint.Ref, e.authToken)
	if insightIssuesTotal(t, body) != 1 || !strings.Contains(body, pickedBack) {
		t.Fatalf("picked sprint drill-down = %s", body)
	}
	body = e.uiGet(t, scope+"&view_sprint="+sprint.Ref+"&as_of="+day, e.authToken)
	if insightIssuesTotal(t, body) != 0 || !strings.Contains(body, pickedBack) ||
		!strings.Contains(body, `href="`+e.projectPath()+`/insights/issues?status=todo%2Cin_progress%2Cdone&amp;view_sprint=`+sprint.Ref+`"`) {
		t.Fatalf("burn-up drill-down with a picked sprint = %s", body)
	}
	if body = e.uiGet(t, scope+"&view_sprint="+sprint.Ref, e.authToken); insightIssuesTotal(t, body) != 3 || !strings.Contains(body, pickedBack) {
		t.Fatalf("burn-up drill-down now with a picked sprint = %s", body)
	}

	for _, tt := range []struct {
		name string
		path string
		want int
	}{
		{name: "no status", path: insights + "/issues", want: http.StatusBadRequest},
		{name: "unknown status", path: insights + "/issues?status=blocked", want: http.StatusBadRequest},
		{name: "bad date", path: scope + "&as_of=yesterday", want: http.StatusBadRequest},
		{name: "bad offset", path: scope + "&offset=-3", want: http.StatusBadRequest},
		{name: "bad range", path: scope + "&range=forever", want: http.StatusBadRequest},
		{name: "missing sprint", path: scope + "&sprint=sprint-42", want: http.StatusNotFound},
		{name: "bad picked sprint", path: scope + "&view_sprint=42", want: http.StatusBadRequest},
	} {
		res := e.uiDoNoRedirect(t, http.MethodGet, tt.path, e.authToken, nil)
		res.Body.Close()
		if res.StatusCode != tt.want {
			t.Fatalf("%s code = %d, want %d", tt.name, res.StatusCode, tt.want)
		}
	}

	_, outsiderToken := e.mustUserToken(t, "ui-drill-outsider")
	res := e.uiDoNoRedirect(t, http.MethodGet, scope, outsiderToken, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("private drill-down for outsider code = %d", res.StatusCode)
	}
	res = e.uiDoNoRedirect(t, http.MethodGet, scope, "", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous private drill-down code = %d location = %q", res.StatusCode, res.Header.Get("Location"))
	}

	// On a public project the public sees the chart and its drill-down
	// without the private issue, and they still agree.
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, e.projectID, model.ProjectAccessPublic); err != nil {
		t.Fatalf("UpdateProjectAccessMode: %v", err)
	}
	res = e.uiDoNoRedirect(t, http.MethodGet, insights, "", nil)
	publicChart := insightChartJSON(t, readBody(t, res), "insight-burnup")
	res.Body.Close()
	res = e.uiDoNoRedirect(t, http.MethodGet, scope, "", nil)
	publicBody := readBody(t, res)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || strings.Contains(publicBody, "drill private issue") {
		t.Fatalf("anonymous public drill-down code = %d body = %s", res.StatusCode, publicBody)
	}
	if got, want := insightIssuesTotal(t, publicBody), insightLatest(t, publicChart, "scope"); got != want || got != 2 {
		t.Fatalf("public drill-down total = %d, chart scope = %d, want 2", got, want)
	}
}
