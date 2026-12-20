package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bradleymackey/track-slash/internal/model"
)

// InsightIssuesMaxLimit caps one page of a chart drill-down.
const InsightIssuesMaxLimit = 100

// InsightIssuesParams selects the issues behind one point of an insight
// chart: the live issues whose status at At was one of Statuses, optionally
// only those in a sprint at that instant.
type InsightIssuesParams struct {
	ProjectID uuid.UUID
	Statuses  []model.Status
	// At is the instant the chart point measures. The issues counted are the
	// ones whose last status change before At left them in one of Statuses,
	// exactly as GetProjectInsights counts them at a period's end.
	At time.Time
	// SprintID keeps only issues that were members of this sprint at At, as
	// the sprint burn-up counts them.
	SprintID *uuid.UUID
	// IncludePrivate counts private issues too; see ProjectInsightsParams.
	IncludePrivate bool
	Limit          int
	Offset         int
}

// InsightIssues is one page of a chart drill-down. Total counts every match,
// so it equals the chart value the drill-down was opened from.
type InsightIssues struct {
	Issues []model.Issue
	Total  int
}

// ListInsightIssues lists the issues an insight chart counted at one instant,
// newest first. It shares the status timeline GetProjectInsights draws from,
// so a drill-down never disagrees with the point it was opened from. Issues
// carry their current fields; only the status filter is historical.
//
// Both queries run in one read-only transaction, so the bare `return err`
// paths are defensive: only a database failure reaches them.
func (s *Store) ListInsightIssues(ctx context.Context, p InsightIssuesParams) (InsightIssues, error) {
	statuses := issueStatusFilters("", p.Statuses)
	if len(statuses) == 0 {
		return InsightIssues{}, fmt.Errorf("at least one status is required: %w", ErrConflict)
	}
	for _, status := range statuses {
		if !model.Status(status).Valid() {
			return InsightIssues{}, fmt.Errorf("invalid status %q: %w", status, ErrConflict)
		}
	}
	if p.At.IsZero() {
		return InsightIssues{}, fmt.Errorf("an instant is required: %w", ErrConflict)
	}
	limit := p.Limit
	if limit <= 0 || limit > InsightIssuesMaxLimit {
		limit = InsightIssuesMaxLimit
	}
	offset := max(p.Offset, 0)

	args := []any{p.ProjectID, p.At.UTC(), statuses}
	sprintFilter := ""
	issues := insightAllIssues
	if p.SprintID != nil {
		issues = insightSprintIssuesSQL("$4")
		args = append(args, *p.SprintID)
		sprintFilter = `
		  AND EXISTS (
			SELECT 1 FROM sprint_issue_memberships m
			WHERE m.sprint_id = $4 AND m.issue_id = si.issue_id
			  AND m.added_at < $2
			  AND (m.removed_at IS NULL OR m.removed_at >= $2)
		  )`
	}
	matched := `
		WITH ` + insightIssueHistoryCTE(p.IncludePrivate, issues) + `
		SELECT si.issue_id
		FROM status_intervals si
		WHERE si.valid_from < $2
		  AND (si.valid_to IS NULL OR si.valid_to >= $2)
		  AND si.status = ANY($3::text[])` + sprintFilter

	out := InsightIssues{Issues: []model.Issue{}}
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*)::INT FROM (`+matched+`) matched`, args...).Scan(&out.Total); err != nil {
			return err
		}
		if out.Total == 0 || offset >= out.Total {
			return nil
		}
		pageArgs := append(args, limit, offset)
		rows, err := tx.Query(ctx, `
			SELECT i.id, i.project_id, u.username, pr.key, i.number, i.title, i.description, i.status, i.close_reason, i.priority, i.worker, i.private,
			       i.assignee_id, i.reporter_id, i.sprint_id, i.parent_issue_id, i.due_date, i.created_at, i.updated_at
			FROM (`+matched+`) matched
			JOIN issues i ON i.id = matched.issue_id
			JOIN projects pr ON pr.id = i.project_id
			JOIN users u ON u.id = pr.owner_id
			ORDER BY i.number DESC
			LIMIT $`+fmt.Sprint(len(pageArgs)-1)+` OFFSET $`+fmt.Sprint(len(pageArgs)), pageArgs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			issue, err := scanIssue(rows)
			if err != nil {
				return err
			}
			out.Issues = append(out.Issues, issue)
		}
		return rows.Err()
	})
	if err != nil {
		return InsightIssues{}, err
	}
	out.Issues, err = s.hydrateIssues(ctx, out.Issues)
	if err != nil {
		return InsightIssues{}, err
	}
	return out, nil
}
