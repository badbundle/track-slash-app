package seed

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

// Execer runs a statement. A *pgxpool.Pool is one.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// ScaleSummary reports the projects RunScale made or found.
type ScaleSummary struct {
	Dense ProjectSummary
	Empty ProjectSummary
}

const (
	scaleIssueCount = 300
	scaleHistory    = 20 // days of history before today
)

// RunScale adds two projects for checking layouts at the edges: a dense one,
// with hundreds of issues, tags, private issues and an active sprint whose
// scope changed while it ran, and an empty one in sprint mode with nothing in
// it. It uses the account Run makes, and like Run it leaves a project that
// already has content alone.
//
// The store stamps every change with the current time, so the dense
// project's history is written a day at a time, oldest first, and everything
// the project holds is moved back a day after each one. db runs those moves.
func RunScale(ctx context.Context, st *store.Store, db Execer, opts Options) (ScaleSummary, error) {
	opts, err := normalizeOptions(opts)
	if err != nil {
		return ScaleSummary{}, err
	}
	user, _, err := ensureAccount(ctx, st, opts)
	if err != nil {
		return ScaleSummary{}, err
	}
	var out ScaleSummary

	empty, created, err := ensureProject(ctx, st, user.ID, projectDefinition{
		Key:         opts.ProjectPrefix + "NONE",
		Name:        "Fresh Start",
		Description: "A project with nothing in it yet.",
	})
	if err != nil {
		return ScaleSummary{}, err
	}
	out.Empty = ProjectSummary{Project: empty, CreatedProject: created}
	// A project of that key the seed did not just make is left as it is.
	if created {
		if empty, err = st.SetProjectSprintsEnabled(ctx, empty.ID, true); err != nil {
			return ScaleSummary{}, err
		}
		out.Empty.Project, out.Empty.Seeded = empty, true
	} else {
		out.Empty.ExistingContent = true
	}

	dense, created, err := ensureProject(ctx, st, user.ID, projectDefinition{
		Key:         opts.ProjectPrefix + "LOAD",
		Name:        "Platform Backlog",
		Description: "A busy project: hundreds of issues and a sprint whose scope changed while it ran.",
	})
	if err != nil {
		return ScaleSummary{}, err
	}
	out.Dense = ProjectSummary{Project: dense, CreatedProject: created}
	hasContent, err := projectHasContent(ctx, st, dense.ID)
	if err != nil {
		return ScaleSummary{}, err
	}
	if hasContent {
		out.Dense.ExistingContent = true
		return out, nil
	}
	if err := seedScaleProject(ctx, st, db, user.ID, dense, opts, &out.Dense); err != nil {
		return ScaleSummary{}, err
	}
	out.Dense.Seeded = true
	return out, nil
}

var (
	scaleTasks = []string{
		"Speed up", "Add an empty state to", "Handle timeouts in", "Add keyboard support to",
		"Paginate", "Cache results in", "Tidy the copy in", "Log failures in", "Document", "Retry errors in",
	}
	scaleAreas = []string{
		"billing", "search", "onboarding", "reports", "sync",
		"exports", "notifications", "permissions", "the mobile app", "the API",
	}
	scaleSuffixes = []string{"", " for teams", " on slow networks"}
	scalePriority = []model.IssuePriority{
		model.PriorityP2, model.PriorityP3, model.PriorityP1, model.PriorityP2, model.PriorityP4, model.PriorityP0, model.PriorityP3,
	}
	scaleTags = []struct {
		name  string
		color model.IssueTagColor
	}{
		{"bug", model.TagColorRed}, {"ui", model.TagColorTeal}, {"backend", model.TagColorAmber}, {"docs", model.TagColorSlate},
	}
)

// scaleTitle names issue n; the first 300 are all different.
func scaleTitle(n int) string {
	task := scaleTasks[n%len(scaleTasks)]
	area := scaleAreas[(n/len(scaleTasks))%len(scaleAreas)]
	suffix := scaleSuffixes[(n/(len(scaleTasks)*len(scaleAreas)))%len(scaleSuffixes)]
	return task + " " + area + suffix
}

// The dense project's timeline, in days before today:
//
//	20      300 issues are filed; sprint 1 starts with 30 of them.
//	19-12   sprint 1 works through its issues; some backlog issues finish.
//	11      sprint 1 completes and the rest go back to the backlog.
//	9       sprint 2 starts with 40 issues, five with sub-issues.
//	8-0     sprint 2 moves along: 6 issues join on day 6, 3 leave on
//	        day 4 and 4 more join on day 2; a few are cancelled.
//
// Sprint 3 is planned with 15 issues. Every 13th issue is private.
func seedScaleProject(ctx context.Context, st *store.Store, db Execer, userID uuid.UUID, project model.Project, opts Options, summary *ProjectSummary) error {
	project, err := st.SetProjectSprintsEnabled(ctx, project.ID, true)
	if err != nil {
		return err
	}
	summary.Project = project
	today := opts.Now
	day := func(daysAgo int) *time.Time {
		d := today.AddDate(0, 0, -daysAgo)
		return &d
	}
	shift := func() error {
		for _, stmt := range []string{
			`UPDATE issues SET created_at = created_at - interval '1 day', updated_at = updated_at - interval '1 day' WHERE project_id = $1`,
			`UPDATE sprints SET created_at = created_at - interval '1 day', updated_at = updated_at - interval '1 day', completed_at = completed_at - interval '1 day' WHERE project_id = $1`,
			`UPDATE sprint_issue_memberships SET added_at = added_at - interval '1 day', removed_at = removed_at - interval '1 day' WHERE project_id = $1`,
			`UPDATE project_changelog_entries SET created_at = created_at - interval '1 day' WHERE project_id = $1`,
			`UPDATE issue_tags SET created_at = created_at - interval '1 day', updated_at = updated_at - interval '1 day' WHERE project_id = $1`,
		} {
			if _, err := db.Exec(ctx, stmt, project.ID); err != nil {
				return fmt.Errorf("move history back: %w", err)
			}
		}
		return nil
	}
	setStatus := func(issue model.Issue, status model.Status) error {
		params := store.UpdateIssueParams{Status: &status}
		if status == model.StatusClosed {
			reason := model.CloseReasonWontDo
			params.CloseReason = &reason
		}
		_, err := st.UpdateIssue(ctx, issue.ID, params)
		return err
	}
	setSprint := func(issue model.Issue, sprintID *uuid.UUID) error {
		params := store.UpdateIssueParams{SprintID: sprintID}
		if sprintID == nil {
			params.ClearSprint = true
		}
		_, err := st.UpdateIssue(ctx, issue.ID, params)
		return err
	}

	tags := make([]model.IssueTag, 0, len(scaleTags))
	for _, def := range scaleTags {
		tag, err := st.CreateIssueTag(ctx, store.CreateIssueTagParams{ProjectID: project.ID, Name: def.name, Color: def.color})
		if err != nil {
			return err
		}
		tags = append(tags, tag)
	}
	issues := make([]model.Issue, 0, scaleIssueCount)
	for n := range scaleIssueCount {
		issue, err := st.CreateIssue(ctx, store.CreateIssueParams{
			ProjectID:  project.ID,
			Title:      scaleTitle(n),
			Priority:   scalePriority[n%len(scalePriority)],
			Private:    n%13 == 12,
			AssigneeID: &userID,
			ReporterID: &userID,
		})
		if err != nil {
			return err
		}
		for i, tag := range tags {
			if (n+i)%(i+3) == 0 {
				if _, err := st.CreateIssueTagLink(ctx, store.CreateIssueTagLinkParams{IssueID: issue.ID, TagID: tag.ID}); err != nil {
					return err
				}
			}
		}
		issues = append(issues, issue)
		summary.IssuesCreated++
	}

	first, err := st.CreateSprint(ctx, store.CreateSprintParams{
		ProjectID: project.ID, Name: "Sprint 1 - Foundations", Goal: "Clear the oldest bugs before the next release.",
		StartDate: day(20), EndDate: day(11),
	})
	if err != nil {
		return err
	}
	summary.SprintsCreated++
	for _, issue := range issues[:30] {
		if err := setSprint(issue, &first.ID); err != nil {
			return err
		}
	}
	if err := activateSprint(ctx, st, first.ID); err != nil {
		return err
	}

	var second model.Sprint
	backlogDone := 100
	for daysAgo := scaleHistory; daysAgo >= 0; daysAgo-- {
		switch {
		case daysAgo <= 19 && daysAgo >= 12:
			// Three start and three finish each day: issues 3k..3k+2 start
			// on the k-th day and finish the next.
			k := 19 - daysAgo
			for _, issue := range issues[3*k : 3*k+3] {
				if err := setStatus(issue, model.StatusInProgress); err != nil {
					return err
				}
			}
			if k > 0 {
				for _, issue := range issues[3*(k-1) : 3*k] {
					if err := setStatus(issue, model.StatusDone); err != nil {
						return err
					}
				}
			}
		case daysAgo == 11:
			if _, err := st.CompleteSprint(ctx, first.ID); err != nil {
				return err
			}
		case daysAgo == 9:
			second, err = st.CreateSprint(ctx, store.CreateSprintParams{
				ProjectID: project.ID, Name: "Sprint 2 - Steady state", Goal: "Make the busiest screens fast and calm.",
				StartDate: day(9), EndDate: day(-4),
			})
			if err != nil {
				return err
			}
			summary.SprintsCreated++
			for _, issue := range issues[30:70] {
				if err := setSprint(issue, &second.ID); err != nil {
					return err
				}
			}
			for i, parent := range []model.Issue{issues[31], issues[34], issues[40], issues[47], issues[55]} {
				for j := range 3 {
					child, err := st.CreateSubIssue(ctx, store.CreateSubIssueParams{
						ParentIssueID: parent.ID,
						Title:         fmt.Sprintf("Step %d of %s", j+1, parent.Title),
						Priority:      model.PriorityP3,
						AssigneeID:    &userID,
						ReporterID:    &userID,
					})
					if err != nil {
						return err
					}
					summary.SubIssuesCreated++
					if j < i%3+1 {
						if err := setStatus(child, model.StatusDone); err != nil {
							return err
						}
					}
				}
			}
			if err := activateSprint(ctx, st, second.ID); err != nil {
				return err
			}
		case daysAgo <= 8:
			// Sprint 2: each day four issues start and three finish.
			k := 8 - daysAgo
			for _, issue := range issues[30+4*k : 30+4*k+4] {
				if err := setStatus(issue, model.StatusInProgress); err != nil {
					return err
				}
			}
			for _, issue := range issues[30+3*k : 30+3*k+3] {
				if err := setStatus(issue, model.StatusDone); err != nil {
					return err
				}
			}
			switch daysAgo {
			case 6:
				for _, issue := range issues[70:76] {
					if err := setSprint(issue, &second.ID); err != nil {
						return err
					}
				}
				if err := setStatus(issues[66], model.StatusClosed); err != nil {
					return err
				}
			case 4:
				for _, issue := range issues[67:70] {
					if err := setSprint(issue, nil); err != nil {
						return err
					}
				}
			case 2:
				for _, issue := range issues[76:80] {
					if err := setSprint(issue, &second.ID); err != nil {
						return err
					}
				}
				if err := setStatus(issues[72], model.StatusClosed); err != nil {
					return err
				}
			}
		}
		// Work outside the sprints: two backlog issues finish most days.
		if daysAgo%3 != 0 {
			for _, issue := range issues[backlogDone : backlogDone+2] {
				if err := setStatus(issue, model.StatusDone); err != nil {
					return err
				}
			}
			backlogDone += 2
		}
		if daysAgo > 0 {
			if err := shift(); err != nil {
				return err
			}
		}
	}

	planned, err := st.CreateSprint(ctx, store.CreateSprintParams{
		ProjectID: project.ID, Name: "Sprint 3 - Next up", Goal: "Pick up what sprint 2 leaves behind.",
		StartDate: day(-5), EndDate: day(-18),
	})
	if err != nil {
		return err
	}
	summary.SprintsCreated++
	for _, issue := range issues[80:95] {
		if err := setSprint(issue, &planned.ID); err != nil {
			return err
		}
	}
	return nil
}
