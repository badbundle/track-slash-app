package seed_test

import (
	"context"
	"testing"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/seed"
	"github.com/bradleymackey/track-slash/internal/store"
	"github.com/bradleymackey/track-slash/internal/testutil"
)

// The scale projects hold what a layout check needs: a dense project with
// hundreds of issues and a running sprint whose scope changed, spread over
// days of history, and an empty one. A second run leaves both alone.
func TestSeedScaleAddsDenseAndEmptyProjects(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	db := testutil.NewMigratedDatabase(t)
	st := store.New(db.Pool)
	opts := seed.Options{
		Username:      "seedscale" + time.Now().Format("150405000000"),
		Password:      "correct-horse-battery",
		Name:          "Seed Scale",
		ProjectPrefix: "S" + time.Now().Format("04050"),
	}

	out, err := seed.RunScale(ctx, st, db.Pool, opts)
	if err != nil {
		t.Fatalf("RunScale: %v", err)
	}
	dense := out.Dense
	if !dense.Seeded || !dense.CreatedProject || dense.IssuesCreated != 300 || dense.SubIssuesCreated != 15 || dense.SprintsCreated != 3 {
		t.Fatalf("dense summary = %+v", dense)
	}
	if dense.Project.Key != opts.ProjectPrefix+"LOAD" || !dense.Project.SprintsEnabled {
		t.Fatalf("dense project = %+v", dense.Project)
	}
	var issues, private, done, closed int
	var earliest time.Time
	if err := db.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE parent_issue_id IS NULL),
		       count(*) FILTER (WHERE private AND parent_issue_id IS NULL),
		       count(*) FILTER (WHERE status = 'done'),
		       count(*) FILTER (WHERE status = 'closed'),
		       min(created_at)
		FROM issues WHERE project_id = $1
	`, dense.Project.ID).Scan(&issues, &private, &done, &closed, &earliest); err != nil {
		t.Fatalf("count issues: %v", err)
	}
	if issues != 300 || private != 23 || done == 0 || closed != 2 {
		t.Fatalf("issues = %d, private = %d, done = %d, closed = %d", issues, private, done, closed)
	}
	if age := time.Since(earliest); age < 19*24*time.Hour || age > 22*24*time.Hour {
		t.Fatalf("history starts %s ago, want about 20 days", age)
	}

	// The running sprint started nine days ago with 40 issues; 10 joined
	// after, one of which was cancelled and so doesn't count as added, and 3
	// left. Members count the private ones, others don't.
	for _, tt := range []struct {
		includePrivate bool
		want           model.ProjectInsightSprintScopeChange
	}{
		{true, model.ProjectInsightSprintScopeChange{Committed: 40, Added: 9, Removed: 3}},
		{false, model.ProjectInsightSprintScopeChange{Committed: 37, Added: 8, Removed: 3}},
	} {
		burnup, err := st.GetActiveSprintBurnup(ctx, store.ActiveSprintBurnupParams{ProjectID: dense.Project.ID, IncludePrivate: tt.includePrivate})
		if err != nil {
			t.Fatalf("GetActiveSprintBurnup: %v", err)
		}
		if burnup == nil || burnup.ScopeChange == nil {
			t.Fatalf("private %t burn-up = %+v", tt.includePrivate, burnup)
		}
		if *burnup.ScopeChange != tt.want {
			t.Fatalf("private %t scope change = %+v, want %+v", tt.includePrivate, *burnup.ScopeChange, tt.want)
		}
		if len(burnup.Points) < 10 || burnup.Points[len(burnup.Points)-1].Completed == 0 || burnup.Points[0].Completed != 0 {
			t.Fatalf("private %t burn-up points = %+v", tt.includePrivate, burnup.Points)
		}
	}

	empty := out.Empty
	if !empty.CreatedProject || empty.Project.Key != opts.ProjectPrefix+"NONE" || !empty.Project.SprintsEnabled {
		t.Fatalf("empty summary = %+v", empty)
	}
	var emptyIssues int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM issues WHERE project_id = $1`, empty.Project.ID).Scan(&emptyIssues); err != nil || emptyIssues != 0 {
		t.Fatalf("empty project issues = %d, %v", emptyIssues, err)
	}

	again, err := seed.RunScale(ctx, st, db.Pool, opts)
	if err != nil {
		t.Fatalf("second RunScale: %v", err)
	}
	if again.Dense.Seeded || !again.Dense.ExistingContent || again.Dense.CreatedProject ||
		again.Empty.Seeded || !again.Empty.ExistingContent || again.Empty.CreatedProject {
		t.Fatalf("second run = %+v", again)
	}
}

func TestSeedScaleRejectsBadOptions(t *testing.T) {
	t.Parallel()
	if _, err := seed.RunScale(context.Background(), nil, nil, seed.Options{Username: "ok", Password: "short"}); err == nil {
		t.Fatal("RunScale accepted a short password")
	}
}
