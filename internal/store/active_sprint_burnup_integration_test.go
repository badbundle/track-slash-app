package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

func burnupAt(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
}

// activeBurnupSprint creates a sprint, activates it and pins the activation to
// startedAt, so the burn-up window and the scope comparison are exact.
func activeBurnupSprint(t *testing.T, env *sprintsTestEnv, name string, startedAt, plannedEnd time.Time) model.Sprint {
	t.Helper()
	sprint := mustCreateSprint(t, env, name, date(startedAt.Year(), startedAt.Month(), startedAt.Day()), plannedEnd)
	mustActivate(t, env, sprint.ID)
	setLatestSprintEventAt(t, env, sprint.ID, startedAt)
	return sprint
}

// burnupIssue creates an issue stamped as created at the given time.
func burnupIssue(t *testing.T, env *sprintsTestEnv, title string, createdAt time.Time) model.Issue {
	t.Helper()
	issue := mustCreateIssue(t, env, title)
	setInsightIssueCreatedAt(t, env, issue.ID, createdAt)
	return issue
}

// burnupMember puts an issue in a sprint and stamps the membership as added at
// the given time.
func burnupMember(t *testing.T, env *sprintsTestEnv, issue model.Issue, sprintID uuid.UUID, added time.Time) {
	t.Helper()
	assignIssueToSprint(t, env, issue.ID, sprintID)
	setInsightMembershipTimesFor(t, env, sprintID, issue.ID, added, nil)
}

// pinMembershipRow stamps the n-th membership row (oldest first) an issue has
// in a sprint, for issues that moved out and back in.
func pinMembershipRow(t *testing.T, env *sprintsTestEnv, sprintID, issueID uuid.UUID, n int, added time.Time, removed *time.Time) {
	t.Helper()
	tag, err := env.pool.Exec(env.ctx, `
		UPDATE sprint_issue_memberships SET added_at = $4, removed_at = $5
		WHERE id = (
			SELECT id FROM sprint_issue_memberships WHERE sprint_id = $1 AND issue_id = $2
			ORDER BY id OFFSET $3 LIMIT 1
		)
	`, sprintID, issueID, n, added, removed)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("pin membership row %d: rows %d err %v", n, tag.RowsAffected(), err)
	}
}

func burnupScopeChange(t *testing.T, burnup *model.ProjectInsightSprintBurnup, committed, added, removed int) {
	t.Helper()
	if burnup == nil || burnup.ScopeChange == nil {
		t.Fatalf("scope change missing: %+v", burnup)
	}
	want := model.ProjectInsightSprintScopeChange{Committed: committed, Added: added, Removed: removed}
	if *burnup.ScopeChange != want {
		t.Fatalf("scope change = %+v, want %+v", *burnup.ScopeChange, want)
	}
}

func TestGetActiveSprintBurnupNilWithoutActiveSprint(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	params := store.ActiveSprintBurnupParams{ProjectID: env.projectID, IncludePrivate: true, Now: burnupAt(time.April, 15, 12, 0)}

	got, err := env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil || got != nil {
		t.Fatalf("no sprints = %+v, %v; want nil, nil", got, err)
	}

	planned := mustCreateSprint(t, env, "Planned", date(2026, 4, 20), date(2026, 4, 30))
	got, err = env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil || got != nil {
		t.Fatalf("planned only = %+v, %v; want nil, nil", got, err)
	}

	// A completed sprint is history. It is never shown in place of an active one.
	done := activeBurnupSprint(t, env, "Done", burnupAt(time.April, 1, 9, 0), date(2026, 4, 10))
	issue := burnupIssue(t, env, "carried", burnupAt(time.March, 30, 9, 0))
	burnupMember(t, env, issue, done.ID, burnupAt(time.March, 31, 9, 0))
	if _, err := env.store.CompleteSprint(env.ctx, done.ID); err != nil {
		t.Fatalf("CompleteSprint: %v", err)
	}
	got, err = env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil || got != nil {
		t.Fatalf("completed only = %+v, %v; want nil, nil", got, err)
	}
	// Its burn-up on Insights has no scope change: completion ended every
	// membership, so nothing is "in the sprint now" to compare with.
	insights, err := env.store.GetProjectInsights(env.ctx, store.ProjectInsightsParams{ProjectID: env.projectID, SprintID: &done.ID, Now: params.Now})
	if err != nil || insights.Sprints.Burnup == nil || insights.Sprints.Burnup.ScopeChange != nil {
		t.Fatalf("completed sprint burn-up = %+v, %v; want no scope change", insights.Sprints.Burnup, err)
	}

	// Activating the planned sprint makes it the answer, and the default
	// clock is used when Now is zero.
	mustActivate(t, env, planned.ID)
	got, err = env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID})
	if err != nil || got == nil || got.SprintID != planned.ID || got.Status != model.SprintStatusActive || got.Ref != planned.Ref {
		t.Fatalf("active = %+v, %v", got, err)
	}
	// Completing the first sprint carried its unfinished issue here, before
	// this sprint started, so it is committed.
	if len(got.Points) != 1 || got.Points[0].Scope != 1 {
		t.Fatalf("active sprint points = %+v", got.Points)
	}
	burnupScopeChange(t, got, 1, 0, 0)

	// An unknown project has no active sprint either.
	got, err = env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: uuid.New(), Now: params.Now})
	if err != nil || got != nil {
		t.Fatalf("unknown project = %+v, %v; want nil, nil", got, err)
	}
}

// One sprint that exercises every way an issue enters, leaves or changes
// status around the moment the sprint starts, checked both through the new
// store method and through GetProjectInsights.
func TestGetActiveSprintBurnupScopeAndStatusHistory(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	startedAt := burnupAt(time.April, 10, 9, 0)
	now := burnupAt(time.April, 12, 15, 0)
	sprint := activeBurnupSprint(t, env, "Sprint", startedAt, date(2026, 4, 23))
	created := burnupAt(time.April, 1, 8, 0)

	// Committed and still to do.
	todo := burnupIssue(t, env, "todo", created)
	burnupMember(t, env, todo, sprint.ID, burnupAt(time.April, 9, 9, 0))
	// A sub-issue can't join a sprint (the database forbids it), so its
	// parent is the unit of scope and the sub-issue adds nothing.
	sub, err := env.store.CreateSubIssue(env.ctx, store.CreateSubIssueParams{ParentIssueID: todo.ID, Title: "sub-issue"})
	if err != nil {
		t.Fatalf("CreateSubIssue: %v", err)
	}
	setInsightIssueCreatedAt(t, env, sub.ID, created)
	setInsightIssueStatus(t, env, sub.ID, model.StatusDone, burnupAt(time.April, 10, 13, 0))
	if _, err := env.store.UpdateIssue(env.ctx, sub.ID, store.UpdateIssueParams{SprintID: &sprint.ID}); err == nil {
		t.Fatal("a sub-issue was assigned to a sprint")
	}
	// Committed and finished after the start.
	done := burnupIssue(t, env, "done", created)
	burnupMember(t, env, done, sprint.ID, burnupAt(time.April, 9, 9, 0))
	setInsightIssueStatus(t, env, done.ID, model.StatusDone, burnupAt(time.April, 10, 14, 0))
	// Committed, then cancelled mid-sprint: it leaves scope but not the sprint.
	cancelledLater := burnupIssue(t, env, "cancelled later", created)
	burnupMember(t, env, cancelledLater, sprint.ID, burnupAt(time.April, 9, 9, 0))
	setInsightIssueStatus(t, env, cancelledLater.ID, model.StatusClosed, burnupAt(time.April, 11, 10, 0))
	// Already cancelled when the sprint started, so never committed.
	cancelledEarlier := burnupIssue(t, env, "cancelled earlier", created)
	burnupMember(t, env, cancelledEarlier, sprint.ID, burnupAt(time.April, 9, 9, 0))
	setInsightIssueStatus(t, env, cancelledEarlier.ID, model.StatusClosed, burnupAt(time.April, 8, 9, 0))
	// Committed, then moved out of the sprint for good.
	removed := burnupIssue(t, env, "removed", created)
	burnupMember(t, env, removed, sprint.ID, burnupAt(time.April, 9, 9, 0))
	moveOut := burnupAt(time.April, 11, 8, 0)
	setInsightMembershipTimesFor(t, env, sprint.ID, removed.ID, burnupAt(time.April, 9, 9, 0), &moveOut)
	// Added after the start and still in scope.
	added := burnupIssue(t, env, "added", created)
	burnupMember(t, env, added, sprint.ID, burnupAt(time.April, 11, 9, 0))
	// Added after the start, then cancelled: out of scope now.
	addedCancelled := burnupIssue(t, env, "added then cancelled", created)
	burnupMember(t, env, addedCancelled, sprint.ID, burnupAt(time.April, 11, 9, 0))
	setInsightIssueStatus(t, env, addedCancelled.ID, model.StatusClosed, burnupAt(time.April, 11, 12, 0))
	// Moved out and back in after the start: neither added nor removed.
	bounced := burnupIssue(t, env, "bounced", created)
	burnupMember(t, env, bounced, sprint.ID, burnupAt(time.April, 9, 9, 0))
	if _, err := env.store.UpdateIssue(env.ctx, bounced.ID, store.UpdateIssueParams{ClearSprint: true}); err != nil {
		t.Fatalf("clear sprint: %v", err)
	}
	assignIssueToSprint(t, env, bounced.ID, sprint.ID)
	bounceOut := burnupAt(time.April, 10, 12, 0)
	pinMembershipRow(t, env, sprint.ID, bounced.ID, 0, burnupAt(time.April, 9, 9, 0), &bounceOut)
	pinMembershipRow(t, env, sprint.ID, bounced.ID, 1, burnupAt(time.April, 11, 10, 0), nil)
	// Done before the start, reopened after it.
	reopened := burnupIssue(t, env, "reopened", created)
	burnupMember(t, env, reopened, sprint.ID, burnupAt(time.April, 9, 9, 0))
	setInsightIssueStatus(t, env, reopened.ID, model.StatusDone, burnupAt(time.April, 9, 18, 0))
	setInsightIssueStatus(t, env, reopened.ID, model.StatusTodo, burnupAt(time.April, 10, 12, 0))

	burnup, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: now})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup: %v", err)
	}
	if burnup == nil || burnup.SprintID != sprint.ID || burnup.Status != model.SprintStatusActive || burnup.Estimated ||
		!burnup.Start.Equal(burnupAt(time.April, 10, 0, 0)) || !burnup.End.Equal(burnupAt(time.April, 24, 0, 0)) ||
		burnup.Days != 14 || len(burnup.Points) != 3 || !burnup.Points[2].PeriodEnd.Equal(now) {
		t.Fatalf("burn-up = %+v", burnup)
	}
	// Committed: todo, done, cancelled later, removed, bounced and reopened.
	// Added: one. Removed: one.
	burnupScopeChange(t, burnup, 6, 1, 1)
	for i, want := range []struct{ scope, completed, cancelled int }{
		{scope: 5, completed: 1, cancelled: 1}, // Apr 10: the reopened issue is back to do
		{scope: 5, completed: 1, cancelled: 3}, // Apr 11
		{scope: 5, completed: 1, cancelled: 3}, // Apr 12 up to now
	} {
		got := burnup.Points[i]
		if got.Scope != want.scope || got.Completed != want.completed || got.Cancelled != want.cancelled {
			t.Fatalf("point %d = %+v, want %+v", i, got, want)
		}
	}

	// The Insights burn-up carries the same comparison.
	insights, err := env.store.GetProjectInsights(env.ctx, store.ProjectInsightsParams{ProjectID: env.projectID, Now: now})
	if err != nil {
		t.Fatalf("GetProjectInsights: %v", err)
	}
	burnupScopeChange(t, insights.Sprints.Burnup, 6, 1, 1)
}

func TestGetActiveSprintBurnupMidnightBoundaries(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	startedAt := burnupAt(time.April, 10, 23, 30)
	midnight := burnupAt(time.April, 12, 0, 0)
	sprint := activeBurnupSprint(t, env, "Sprint", startedAt, date(2026, 4, 11))
	created := burnupAt(time.April, 1, 8, 0)

	// Finished exactly at midnight, so it counts from the next day.
	finishes := burnupIssue(t, env, "finishes at midnight", created)
	burnupMember(t, env, finishes, sprint.ID, burnupAt(time.April, 10, 10, 0))
	setInsightIssueStatus(t, env, finishes.ID, model.StatusDone, burnupAt(time.April, 11, 0, 0))
	// Joined at the very instant the sprint started: committed.
	atStart := burnupIssue(t, env, "joined at start", created)
	burnupMember(t, env, atStart, sprint.ID, startedAt)
	// Joined one second later: added.
	late := burnupIssue(t, env, "joined a second later", created)
	burnupMember(t, env, late, sprint.ID, startedAt.Add(time.Second))
	// Left at the very instant the sprint started: never committed or removed.
	leftAtStart := burnupIssue(t, env, "left at start", created)
	leftAt := startedAt
	burnupMember(t, env, leftAtStart, sprint.ID, burnupAt(time.April, 10, 10, 0))
	setInsightMembershipTimesFor(t, env, sprint.ID, leftAtStart.ID, burnupAt(time.April, 10, 10, 0), &leftAt)
	// Cancelled at the very instant the sprint started: out of scope at the start.
	cancelledAtStart := burnupIssue(t, env, "cancelled at start", created)
	burnupMember(t, env, cancelledAtStart, sprint.ID, burnupAt(time.April, 10, 10, 0))
	setInsightIssueStatus(t, env, cancelledAtStart.ID, model.StatusClosed, startedAt)

	burnup, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: midnight})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup: %v", err)
	}
	// Now is midnight, so the last day closes at midnight and no empty day opens.
	if burnup == nil || burnup.Days != 2 || len(burnup.Points) != 2 ||
		!burnup.End.Equal(midnight) || !burnup.Points[1].PeriodEnd.Equal(midnight) {
		t.Fatalf("burn-up = %+v", burnup)
	}
	burnupScopeChange(t, burnup, 2, 1, 0)
	if first, second := burnup.Points[0], burnup.Points[1]; first.Completed != 0 || second.Completed != 1 ||
		first.Scope != 3 || second.Scope != 3 || first.Cancelled != 1 {
		t.Fatalf("points = %+v, %+v", first, second)
	}
}

func TestGetActiveSprintBurnupScopeChangeWindow(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	// 2026-04-15 is the last day a sprint started on 2026-01-14 still fits
	// in the 92-day window.
	startedAt := burnupAt(time.January, 14, 9, 0)
	sprint := activeBurnupSprint(t, env, "Long", startedAt, date(2026, 1, 20))
	issue := burnupIssue(t, env, "old", burnupAt(time.January, 1, 9, 0))
	burnupMember(t, env, issue, sprint.ID, burnupAt(time.January, 10, 9, 0))

	burnup, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: burnupAt(time.April, 15, 12, 0)})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup: %v", err)
	}
	if burnup == nil || burnup.Days != 92 || len(burnup.Points) != 92 || !burnup.Start.Equal(burnupAt(time.January, 14, 0, 0)) {
		t.Fatalf("burn-up at the window edge = %+v", burnup)
	}
	burnupScopeChange(t, burnup, 1, 0, 0)

	// A day later the window starts after the sprint did, so the start can't
	// be compared with now.
	burnup, err = env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: burnupAt(time.April, 16, 12, 0)})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup truncated: %v", err)
	}
	if burnup == nil || burnup.Days != 92 || len(burnup.Points) != 92 || !burnup.Start.Equal(burnupAt(time.January, 15, 0, 0)) || burnup.ScopeChange != nil {
		t.Fatalf("truncated burn-up = %+v", burnup)
	}
}

func TestGetActiveSprintBurnupScopeChangeNeedsRecordedStartAndExactMemberships(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := burnupAt(time.April, 15, 12, 0)
	sprint := activeBurnupSprint(t, env, "Sprint", burnupAt(time.April, 10, 9, 0), date(2026, 4, 20))
	issue := burnupIssue(t, env, "member", burnupAt(time.April, 1, 9, 0))
	burnupMember(t, env, issue, sprint.ID, burnupAt(time.April, 9, 9, 0))
	params := store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: now}

	burnup, err := env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup: %v", err)
	}
	burnupScopeChange(t, burnup, 1, 0, 0)

	// Memberships the migration had to estimate say nothing about the start.
	if _, err := env.pool.Exec(env.ctx, `UPDATE sprint_issue_memberships SET backfilled = true WHERE sprint_id = $1`, sprint.ID); err != nil {
		t.Fatalf("mark backfilled: %v", err)
	}
	burnup, err = env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup backfilled: %v", err)
	}
	if burnup == nil || !burnup.Estimated || burnup.ScopeChange != nil || len(burnup.Points) == 0 {
		t.Fatalf("backfilled burn-up = %+v", burnup)
	}
	if _, err := env.pool.Exec(env.ctx, `UPDATE sprint_issue_memberships SET backfilled = false WHERE sprint_id = $1`, sprint.ID); err != nil {
		t.Fatalf("clear backfilled: %v", err)
	}

	// A sprint activated before activations were recorded starts on its
	// planned start date, which is not the instant it began.
	if _, err := env.pool.Exec(env.ctx, `DELETE FROM project_changelog_entries WHERE entity = 'sprint' AND entity_id = $1 AND op = 'update'`, sprint.ID); err != nil {
		t.Fatalf("drop activation row: %v", err)
	}
	burnup, err = env.store.GetActiveSprintBurnup(env.ctx, params)
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup unrecorded: %v", err)
	}
	if burnup == nil || burnup.Estimated || burnup.ScopeChange != nil || !burnup.Start.Equal(burnupAt(time.April, 10, 0, 0)) {
		t.Fatalf("unrecorded burn-up = %+v", burnup)
	}
}

func TestGetActiveSprintBurnupPrivateIssuesNeedIncludePrivate(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := burnupAt(time.April, 15, 12, 0)
	sprint := activeBurnupSprint(t, env, "Sprint", burnupAt(time.April, 10, 9, 0), date(2026, 4, 20))
	created := burnupAt(time.April, 1, 9, 0)

	open := burnupIssue(t, env, "open", created)
	burnupMember(t, env, open, sprint.ID, burnupAt(time.April, 9, 9, 0))
	secret, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: "committed secret", Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private: %v", err)
	}
	setInsightIssueCreatedAt(t, env, secret.ID, created)
	burnupMember(t, env, secret, sprint.ID, burnupAt(time.April, 9, 9, 0))
	secretLater, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: "added secret", Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private later: %v", err)
	}
	setInsightIssueCreatedAt(t, env, secretLater.ID, created)
	burnupMember(t, env, secretLater, sprint.ID, burnupAt(time.April, 12, 9, 0))
	secretGone, err := env.store.CreateIssue(env.ctx, store.CreateIssueParams{ProjectID: env.projectID, Title: "removed secret", Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private removed: %v", err)
	}
	setInsightIssueCreatedAt(t, env, secretGone.ID, created)
	burnupMember(t, env, secretGone, sprint.ID, burnupAt(time.April, 9, 9, 0))
	gone := burnupAt(time.April, 13, 9, 0)
	setInsightMembershipTimesFor(t, env, sprint.ID, secretGone.ID, burnupAt(time.April, 9, 9, 0), &gone)

	hidden, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: now})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup viewer: %v", err)
	}
	burnupScopeChange(t, hidden, 1, 0, 0)
	if last := hidden.Points[len(hidden.Points)-1]; last.Scope != 1 {
		t.Fatalf("viewer last point = %+v", last)
	}

	shown, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, IncludePrivate: true, Now: now})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup member: %v", err)
	}
	burnupScopeChange(t, shown, 3, 1, 1)
	if last := shown.Points[len(shown.Points)-1]; last.Scope != 3 {
		t.Fatalf("member last point = %+v", last)
	}
}

// The board lists at most 200 issues. The burn-up counts every one.
func TestGetActiveSprintBurnupCountsMoreThanABoardPage(t *testing.T) {
	t.Parallel()
	env := newInsightsEnv(t)
	now := burnupAt(time.April, 15, 12, 0)
	sprint := activeBurnupSprint(t, env, "Big", burnupAt(time.April, 10, 9, 0), date(2026, 4, 20))
	const total = 205
	for i := 0; i < total; i++ {
		issue := mustCreateIssue(t, env, "bulk")
		assignIssueToSprint(t, env, issue.ID, sprint.ID)
	}
	if _, err := env.pool.Exec(env.ctx, `UPDATE issues SET created_at = $2 WHERE project_id = $1`, env.projectID, burnupAt(time.April, 1, 9, 0)); err != nil {
		t.Fatalf("pin created_at: %v", err)
	}
	setInsightMembershipTimes(t, env, sprint.ID, burnupAt(time.April, 9, 9, 0), nil)

	burnup, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: now})
	if err != nil {
		t.Fatalf("GetActiveSprintBurnup: %v", err)
	}
	burnupScopeChange(t, burnup, total, 0, 0)
	if last := burnup.Points[len(burnup.Points)-1]; last.Scope != total || last.Todo != total {
		t.Fatalf("last point = %+v", last)
	}
}

func TestGetActiveSprintBurnupReturnsDatabaseErrors(t *testing.T) {
	t.Parallel()

	t.Run("cancelled context", func(t *testing.T) {
		t.Parallel()
		env := newInsightsEnv(t)
		ctx, cancel := context.WithCancel(env.ctx)
		cancel()
		if _, err := env.store.GetActiveSprintBurnup(ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID}); err == nil {
			t.Fatal("GetActiveSprintBurnup with a cancelled context returned no error")
		}
	})

	t.Run("sprint lookup fails", func(t *testing.T) {
		t.Parallel()
		env := newInsightsEnv(t)
		if _, err := env.pool.Exec(env.ctx, `ALTER TABLE sprints RENAME COLUMN deleted_at TO gone_at`); err != nil {
			t.Fatalf("break sprints: %v", err)
		}
		if _, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID}); err == nil {
			t.Fatal("GetActiveSprintBurnup with a broken sprints table returned no error")
		}
	})

	t.Run("scope change query fails", func(t *testing.T) {
		t.Parallel()
		env := newInsightsEnv(t)
		activeBurnupSprint(t, env, "Sprint", burnupAt(time.April, 10, 9, 0), date(2026, 4, 20))
		// The burn-up header only reads sprint_id and backfilled, so it still
		// succeeds and the scope comparison is the first query to fail.
		if _, err := env.pool.Exec(env.ctx, `ALTER TABLE sprint_issue_memberships RENAME COLUMN removed_at TO left_at`); err != nil {
			t.Fatalf("break memberships: %v", err)
		}
		if _, err := env.store.GetActiveSprintBurnup(env.ctx, store.ActiveSprintBurnupParams{ProjectID: env.projectID, Now: burnupAt(time.April, 15, 12, 0)}); err == nil {
			t.Fatal("GetActiveSprintBurnup with broken memberships returned no error")
		}
	})
}
