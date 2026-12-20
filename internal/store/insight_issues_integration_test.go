package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

func insightIssueTitles(issues []model.Issue) []string {
	titles := make([]string, len(issues))
	for i, issue := range issues {
		titles[i] = issue.Title
	}
	slices.Sort(titles)
	return titles
}

// Every count a burn-up or cumulative flow point shows must list exactly that
// many issues when drilled into, for every reader.
func TestListInsightIssuesMatchesEveryFlowPoint(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	at := func(day, hour int) time.Time { return time.Date(2026, 4, day, hour, 0, 0, 0, time.UTC) }

	a := mustCreateIssue(t, env, "reopened then finished")
	setInsightIssueCreatedAt(t, env, a.ID, at(8, 10))
	setInsightIssueStatus(t, env, a.ID, model.StatusInProgress, at(9, 10))
	setInsightIssueStatus(t, env, a.ID, model.StatusDone, at(10, 10))
	setInsightIssueStatus(t, env, a.ID, model.StatusTodo, at(12, 10))
	setInsightIssueStatus(t, env, a.ID, model.StatusDone, at(14, 10))

	b := mustCreateIssue(t, env, "cancelled")
	setInsightIssueCreatedAt(t, env, b.ID, at(9, 0))
	setInsightIssueStatus(t, env, b.ID, model.StatusClosed, at(11, 23))

	c := mustCreateIssue(t, env, "older open issue")
	setInsightIssueCreatedAt(t, env, c.ID, at(1, 9))

	d := mustCreateIssue(t, env, "deleted issue")
	setInsightIssueCreatedAt(t, env, d.ID, at(15, 9))
	if err := env.store.DeleteIssue(env.ctx, d.ID); err != nil {
		t.Fatalf("DeleteIssue: %v", err)
	}

	private, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: "private started", Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private: %v", err)
	}
	setInsightIssueCreatedAt(t, env, private.ID, at(10, 9))
	setInsightIssueStatus(t, env, private.ID, model.StatusInProgress, at(13, 0))

	sub, err := env.store.CreateSubIssue(env.ctx, store.CreateSubIssueParams{ParentIssueID: c.ID, Title: "sub-issue done at midnight"})
	if err != nil {
		t.Fatalf("CreateSubIssue: %v", err)
	}
	setInsightIssueCreatedAt(t, env, sub.ID, at(12, 9))
	setInsightIssueStatus(t, env, sub.ID, model.StatusDone, at(16, 0))

	statusSets := map[string][]model.Status{
		"scope":       {model.StatusTodo, model.StatusInProgress, model.StatusDone},
		"started":     {model.StatusInProgress, model.StatusDone},
		"done":        {model.StatusDone},
		"todo":        {model.StatusTodo},
		"in_progress": {model.StatusInProgress},
		"cancelled":   {model.StatusClosed},
	}
	for _, includePrivate := range []bool{false, true} {
		insights, err := env.store.GetProjectInsights(env.ctx, store.ProjectInsightsParams{
			ProjectID:      env.projectID,
			Range:          model.InsightRangeTwoWeeks,
			Now:            now,
			IncludePrivate: includePrivate,
		})
		if err != nil {
			t.Fatalf("GetProjectInsights: %v", err)
		}
		for i, point := range insights.Flow {
			want := map[string]int{
				"scope":       point.Scope,
				"started":     point.Started,
				"done":        point.Done,
				"todo":        point.Todo,
				"in_progress": point.InProgress,
				"cancelled":   point.Cancelled,
			}
			for key, statuses := range statusSets {
				got, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
					ProjectID:      env.projectID,
					Statuses:       statuses,
					At:             point.PeriodEnd,
					IncludePrivate: includePrivate,
				})
				if err != nil {
					t.Fatalf("ListInsightIssues: %v", err)
				}
				if got.Total != want[key] || len(got.Issues) != want[key] {
					t.Fatalf("private=%v flow[%d] %s: drill-down total %d (%d listed), chart %d",
						includePrivate, i, key, got.Total, len(got.Issues), want[key])
				}
			}
		}
	}

	// The same instant, read by name: Apr 13 at its end, before A is done
	// again and while the private issue is in progress.
	got, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID:      env.projectID,
		Statuses:       []model.Status{model.StatusTodo, model.StatusInProgress},
		At:             at(14, 0),
		IncludePrivate: true,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues Apr 13: %v", err)
	}
	if titles := insightIssueTitles(got.Issues); !slices.Equal(titles, []string{"older open issue", "private started", "reopened then finished", "sub-issue done at midnight"}) {
		t.Fatalf("Apr 13 open issues = %v", titles)
	}
	// Issues carry their current fields: A is listed as it is now (Done),
	// though it was counted as To do.
	for _, issue := range got.Issues {
		if issue.ID == a.ID && issue.Status != model.StatusDone {
			t.Fatalf("listed issue status = %s, want current Done", issue.Status)
		}
	}
	// Newest first.
	if got.Issues[0].Number < got.Issues[len(got.Issues)-1].Number {
		t.Fatalf("drill-down order = %d … %d, want newest first", got.Issues[0].Number, got.Issues[len(got.Issues)-1].Number)
	}

	// Pages keep the total and step through the same set.
	page, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID: env.projectID, Statuses: []model.Status{model.StatusTodo, model.StatusInProgress}, At: at(14, 0), IncludePrivate: true,
		Limit: 3, Offset: 3,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues page: %v", err)
	}
	if page.Total != 4 || len(page.Issues) != 1 || page.Issues[0].ID != got.Issues[3].ID {
		t.Fatalf("second page = total %d, %d issues", page.Total, len(page.Issues))
	}
	past, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID: env.projectID, Statuses: []model.Status{model.StatusTodo}, At: at(14, 0), Offset: 50, Limit: -1,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues past the end: %v", err)
	}
	if past.Total != 3 || len(past.Issues) != 0 {
		t.Fatalf("past the end = total %d, %d issues", past.Total, len(past.Issues))
	}
	before, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID: env.projectID, Statuses: []model.Status{model.StatusTodo}, At: at(1, 0), Offset: -5,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues before any issue: %v", err)
	}
	if before.Total != 0 || before.Issues == nil || len(before.Issues) != 0 {
		t.Fatalf("before any issue = %+v", before)
	}
}

func TestListInsightIssuesSprintMembership(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC)
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 0, 0, 0, time.UTC) }

	sprint := mustCreateSprint(t, env, "First", date(2026, 3, 2), date(2026, 3, 6))
	x := mustCreateIssue(t, env, "committed and done")
	y := mustCreateIssue(t, env, "committed and removed")
	z := mustCreateIssue(t, env, "added mid-sprint")
	outside := mustCreateIssue(t, env, "never in the sprint")
	for _, issue := range []model.Issue{x, y, z, outside} {
		setInsightIssueCreatedAt(t, env, issue.ID, at(1, 8))
	}
	assignIssueToSprint(t, env, x.ID, sprint.ID)
	assignIssueToSprint(t, env, y.ID, sprint.ID)
	setInsightMembershipTimes(t, env, sprint.ID, at(1, 9), nil)
	mustActivate(t, env, sprint.ID)
	setLatestSprintEventAt(t, env, sprint.ID, at(2, 9))
	assignIssueToSprint(t, env, z.ID, sprint.ID)
	setInsightMembershipTimesFor(t, env, sprint.ID, z.ID, at(3, 12), nil)
	removed := at(4, 12)
	setInsightMembershipTimesFor(t, env, sprint.ID, y.ID, at(1, 9), &removed)
	setInsightIssueStatus(t, env, x.ID, model.StatusDone, at(4, 10))

	insights, err := env.store.GetProjectInsights(env.ctx, store.ProjectInsightsParams{
		ProjectID: env.projectID,
		Range:     model.InsightRangeThirtyDays,
		SprintID:  &sprint.ID,
		Now:       now,
	})
	if err != nil {
		t.Fatalf("GetProjectInsights: %v", err)
	}
	burnup := insights.Sprints.Burnup
	if burnup == nil || len(burnup.Points) == 0 {
		t.Fatalf("burn-up = %+v", burnup)
	}
	scope := []model.Status{model.StatusTodo, model.StatusInProgress, model.StatusDone}
	for i, point := range burnup.Points {
		for _, check := range []struct {
			statuses []model.Status
			want     int
		}{
			{scope, point.Scope},
			{[]model.Status{model.StatusInProgress, model.StatusDone}, point.Started},
			{[]model.Status{model.StatusDone}, point.Completed},
		} {
			got, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
				ProjectID: env.projectID,
				Statuses:  check.statuses,
				At:        point.PeriodEnd,
				SprintID:  &sprint.ID,
			})
			if err != nil {
				t.Fatalf("ListInsightIssues: %v", err)
			}
			if got.Total != check.want {
				t.Fatalf("sprint point %d %v: drill-down %d, chart %d", i, check.statuses, got.Total, check.want)
			}
		}
	}

	// Mar 3 at its end: X and Y committed, Z added at noon; never the
	// issue outside the sprint.
	got, err := env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID: env.projectID, Statuses: scope, At: at(4, 0), SprintID: &sprint.ID,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues Mar 3: %v", err)
	}
	if titles := insightIssueTitles(got.Issues); !slices.Equal(titles, []string{"added mid-sprint", "committed and done", "committed and removed"}) {
		t.Fatalf("Mar 3 sprint scope = %v", titles)
	}
	// Mar 4 at its end: Y left at noon.
	got, err = env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{
		ProjectID: env.projectID, Statuses: scope, At: at(5, 0), SprintID: &sprint.ID,
	})
	if err != nil {
		t.Fatalf("ListInsightIssues Mar 4: %v", err)
	}
	if titles := insightIssueTitles(got.Issues); !slices.Equal(titles, []string{"added mid-sprint", "committed and done"}) {
		t.Fatalf("Mar 4 sprint scope = %v", titles)
	}
	// Without the sprint, the whole project.
	got, err = env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{ProjectID: env.projectID, Statuses: scope, At: at(5, 0)})
	if err != nil {
		t.Fatalf("ListInsightIssues project: %v", err)
	}
	if got.Total != 4 {
		t.Fatalf("project scope = %d, want 4", got.Total)
	}
	// A sprint from no project matches nothing.
	unknown := uuid.New()
	got, err = env.store.ListInsightIssues(env.ctx, store.InsightIssuesParams{ProjectID: env.projectID, Statuses: scope, At: at(5, 0), SprintID: &unknown})
	if err != nil {
		t.Fatalf("ListInsightIssues unknown sprint: %v", err)
	}
	if got.Total != 0 {
		t.Fatalf("unknown sprint total = %d", got.Total)
	}
}

func TestListInsightIssuesRejectsIncompleteRequests(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := time.Now()
	for name, params := range map[string]store.InsightIssuesParams{
		"no statuses":    {ProjectID: env.projectID, At: now},
		"blank statuses": {ProjectID: env.projectID, At: now, Statuses: []model.Status{""}},
		"bad status":     {ProjectID: env.projectID, At: now, Statuses: []model.Status{"blocked"}},
		"no instant":     {ProjectID: env.projectID, Statuses: []model.Status{model.StatusTodo}},
	} {
		if _, err := env.store.ListInsightIssues(env.ctx, params); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("%s: err = %v, want ErrConflict", name, err)
		}
	}
}
