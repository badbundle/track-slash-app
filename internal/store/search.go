package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
)

// ErrInvalidSearch marks a search the caller got wrong: a query that is empty
// or too long, or a limit or offset out of range. Callers answer it with 400.
var ErrInvalidSearch = errors.New("invalid search")

const (
	// SearchQueryMaxRunes is the longest query Search takes.
	SearchQueryMaxRunes = 100
	// SearchMaxTerms is how many whitespace-separated terms a query keeps. The
	// last term takes the rest of the query, so extra words only narrow it.
	SearchMaxTerms = 8
	// SearchDefaultIssueLimit is the page size when IssueLimit is 0.
	SearchDefaultIssueLimit = 20
	// SearchMaxIssueLimit, SearchMaxIssueOffset and SearchMaxProjectLimit bound
	// the paging a caller may ask for.
	SearchMaxIssueLimit   = 50
	SearchMaxIssueOffset  = 500
	SearchMaxProjectLimit = 10
	// SearchCountCap is where the issue count stops counting.
	SearchCountCap = 1000
)

// SearchMatchKey and SearchMatchTitle say why an issue hit matched; a project
// hit uses SearchMatchKey or SearchMatchName.
const (
	SearchMatchKey   = "key"
	SearchMatchTitle = "title"
	SearchMatchName  = "name"
)

var (
	searchIssueKeyPattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,9})\s*-\s*([0-9]{1,9})$`)
	searchBareNumber      = regexp.MustCompile(`^#?([0-9]{1,9})$`)
)

// SearchProjectScope is a project the caller has already checked the reader
// may read, such as a public project opened by link.
type SearchProjectScope struct {
	ID uuid.UUID
	// IncludePrivate lets private issues of this project into the results. Set
	// it only for a reader who may read them (a member).
	IncludePrivate bool
}

type SearchParams struct {
	// UserID is the signed-in caller; nil is a signed-out one.
	UserID *uuid.UUID
	Query  string
	// Extra adds one project to the caller's own, and its matches rank first.
	Extra *SearchProjectScope
	// OnlyExtra searches Extra alone.
	OnlyExtra bool
	// ProjectLimit is how many project hits to return; 0 returns none.
	ProjectLimit int
	IssueLimit   int
	IssueOffset  int
}

type SearchProjectHit struct {
	Project model.Project
	Match   string
}

type SearchIssueHit struct {
	Issue        model.Issue
	ProjectOwner string
	ProjectKey   string
	ProjectName  string
	Match        string
}

type SearchResults struct {
	Projects         []SearchProjectHit
	Issues           []SearchIssueHit
	IssueCount       int
	IssueCountCapped bool
	HasMoreIssues    bool
}

// NormalizeSearchQuery trims a query and collapses its whitespace. An empty
// query or one over SearchQueryMaxRunes is an error wrapping ErrInvalidSearch.
func NormalizeSearchQuery(q string) (string, error) {
	q = strings.Join(strings.Fields(q), " ")
	if q == "" {
		return "", fmt.Errorf("q is required: %w", ErrInvalidSearch)
	}
	if utf8.RuneCountInString(q) > SearchQueryMaxRunes {
		return "", fmt.Errorf("q must be at most %d characters: %w", SearchQueryMaxRunes, ErrInvalidSearch)
	}
	return q, nil
}

// searchScopeSQL names the projects a search covers: the caller's own (owner
// or member, not blocked) plus Extra, minus deleted ones. Permission filtering
// lives here, so ranking, counting and paging only ever see readable rows.
// $1 user, $2 extra project, $3 extra includes private, $4 only extra.
const searchScopeSQL = `
	WITH ids AS (
		SELECT id, bool_or(is_extra) AS is_extra, bool_or(see_private) AS see_private
		FROM (
			SELECT p.id, false AS is_extra, true AS see_private
			FROM projects p
			JOIN users u ON u.id = p.owner_id
			WHERE p.deleted_at IS NULL AND u.deleted_at IS NULL
			  AND NOT $4::bool AND $1::uuid IS NOT NULL
			  AND (p.owner_id = $1::uuid OR p.id IN (
			      SELECT pm.project_id FROM project_members pm WHERE pm.user_id = $1::uuid
			  ))
			  AND NOT EXISTS (
			      SELECT 1 FROM project_user_blocks b
			      WHERE b.project_id = p.id AND b.user_id = $1::uuid
			  )
			UNION ALL
			SELECT p.id, true, $3::bool
			FROM projects p
			JOIN users u ON u.id = p.owner_id
			WHERE p.id = $2::uuid AND p.deleted_at IS NULL AND u.deleted_at IS NULL
		) scoped
		GROUP BY id
	),
	scope AS (
		SELECT ids.is_extra, ids.see_private, p.id, p.owner_id, u.username, p.key, p.name,
		       p.description, p.image_object_id, p.image_thumbnail_object_id,
		       p.sprints_enabled, p.created_at, p.updated_at
		FROM ids
		JOIN projects p ON p.id = ids.id
		JOIN users u ON u.id = p.owner_id
	)
`

// searchIssueFromSQL is the permission-filtered set of issues a query matches.
// $5 contains patterns (one per term), $6 project key and $7 issue number of
// a KEY-N query, $8 number of a bare N query.
//
// Titles are matched by reading each scoped project's live issues through
// issues_alive. With 50,000 issues in scope that took about 30 ms (TRACK-172),
// so there is no trigram index. One would not be used as the query stands:
// LIKE ALL over an array and the OR with the KEY-N match, which reaches
// through the scope join, keep the planner off a pg_trgm GIN index. Adding
// one means splitting the title match into its own branch first.
const searchIssueFromSQL = `
	FROM issues i
	JOIN scope s ON s.id = i.project_id
	WHERE i.deleted_at IS NULL
	  AND (s.see_private OR NOT i.private)
	  AND (
	      ($6::text IS NOT NULL AND s.key = $6::text AND i.number = $7::int)
	      OR ($8::int IS NOT NULL AND s.is_extra AND i.number = $8::int)
	      OR lower(i.title) LIKE ALL($5::text[])
	  )
`

// searchIssueTierSQL ranks a match; $9 is the lowercased query, $10 its prefix
// LIKE pattern and $11 a regexp for a word that starts with the first term.
const searchIssueTierSQL = `
	CASE
		WHEN ($6::text IS NOT NULL AND s.key = $6::text AND i.number = $7::int)
		  OR ($8::int IS NOT NULL AND s.is_extra AND i.number = $8::int) THEN 0
		WHEN lower(i.title) = $9::text THEN 1
		WHEN lower(i.title) LIKE $10::text THEN 2
		WHEN lower(i.title) ~ $11::text THEN 3
		ELSE 4
	END
`

// Search finds the issues, and optionally the projects, that match a query
// among what the caller may read. The permission filter runs in SQL before
// ranking, counting and paging, so nothing the caller can't see is ever ranked.
func (s *Store) Search(ctx context.Context, p SearchParams) (SearchResults, error) {
	query, err := NormalizeSearchQuery(p.Query)
	if err != nil {
		return SearchResults{}, err
	}
	issueLimit := p.IssueLimit
	if issueLimit == 0 {
		issueLimit = SearchDefaultIssueLimit
	}
	if issueLimit < 1 || issueLimit > SearchMaxIssueLimit {
		return SearchResults{}, fmt.Errorf("limit must be between 1 and %d: %w", SearchMaxIssueLimit, ErrInvalidSearch)
	}
	if p.IssueOffset < 0 || p.IssueOffset > SearchMaxIssueOffset {
		return SearchResults{}, fmt.Errorf("offset must be between 0 and %d: %w", SearchMaxIssueOffset, ErrInvalidSearch)
	}
	if p.ProjectLimit < 0 || p.ProjectLimit > SearchMaxProjectLimit {
		return SearchResults{}, fmt.Errorf("project limit must be between 0 and %d: %w", SearchMaxProjectLimit, ErrInvalidSearch)
	}

	out := SearchResults{Projects: []SearchProjectHit{}, Issues: []SearchIssueHit{}}
	if (p.UserID == nil || p.OnlyExtra) && p.Extra == nil {
		return out, nil
	}
	var userID, extraID any
	extraPrivate := false
	if p.UserID != nil {
		userID = *p.UserID
	}
	if p.Extra != nil {
		extraID = p.Extra.ID
		extraPrivate = p.Extra.IncludePrivate
	}
	scopeArgs := []any{userID, extraID, extraPrivate, p.OnlyExtra}

	terms := strings.SplitN(query, " ", SearchMaxTerms)
	contains := make([]string, len(terms))
	for i, term := range terms {
		contains[i] = "%" + likePattern(term) + "%"
	}
	lowered := strings.ToLower(query)

	if p.ProjectLimit > 0 {
		out.Projects, err = s.searchProjects(ctx, scopeArgs, lowered, contains, p.ProjectLimit)
		if err != nil {
			// defensive: only a DB outage fails here
			return SearchResults{}, err
		}
	}

	var keyText, keyNumber, bareNumber any
	if m := searchIssueKeyPattern.FindStringSubmatch(query); m != nil {
		n, _ := strconv.Atoi(m[2]) // at most 9 digits, never overflows
		keyText, keyNumber = strings.ToUpper(m[1]), n
	}
	if m := searchBareNumber.FindStringSubmatch(query); m != nil {
		n, _ := strconv.Atoi(m[1])
		bareNumber = n
	}
	countArgs := append(append([]any{}, scopeArgs...), contains, keyText, keyNumber, bareNumber)
	rankArgs := []any{
		lowered,
		likePattern(query) + "%",
		`(^|[^[:alnum:]])` + regexp.QuoteMeta(strings.ToLower(terms[0])),
	}

	rows, err := s.db.Query(ctx, searchScopeSQL+`
		SELECT i.id, i.project_id, s.username, s.key, i.number, i.title, i.description, i.status, i.close_reason,
		       i.priority, i.worker, i.private, i.assignee_id, i.reporter_id, i.sprint_id, i.parent_issue_id,
		       i.due_date, i.created_at, i.updated_at,
		       s.name, `+searchIssueTierSQL+` AS tier
		`+searchIssueFromSQL+`
		ORDER BY tier, s.is_extra DESC, (i.status IN ('todo', 'in_progress')) DESC, i.updated_at DESC, i.id
		LIMIT $12 OFFSET $13
	`, append(append(append([]any{}, countArgs...), rankArgs...), issueLimit+1, p.IssueOffset)...)
	if err != nil {
		// defensive: only a DB outage fails here
		return SearchResults{}, err
	}
	defer rows.Close()
	issues := make([]model.Issue, 0, issueLimit+1)
	names := make([]string, 0, issueLimit+1)
	tiers := make([]int, 0, issueLimit+1)
	for rows.Next() {
		var name string
		var tier int
		iss, err := scanIssue(extraScanner{rows: rows, extra: []any{&name, &tier}})
		if err != nil {
			// defensive: only a DB outage fails here
			return SearchResults{}, err
		}
		issues = append(issues, iss)
		names = append(names, name)
		tiers = append(tiers, tier)
	}
	if err := rows.Err(); err != nil {
		// defensive: only a DB outage fails here
		return SearchResults{}, err
	}
	rows.Close()

	out.HasMoreIssues = len(issues) > issueLimit
	if out.HasMoreIssues {
		issues, names, tiers = issues[:issueLimit], names[:issueLimit], tiers[:issueLimit]
	}
	issues, err = s.hydrateIssues(ctx, issues)
	if err != nil {
		// defensive: only a DB outage fails here
		return SearchResults{}, err
	}
	for i, iss := range issues {
		match := SearchMatchTitle
		if tiers[i] == 0 {
			match = SearchMatchKey
		}
		out.Issues = append(out.Issues, SearchIssueHit{
			Issue: iss, ProjectOwner: iss.OwnerUsername, ProjectKey: iss.ProjectKey, ProjectName: names[i], Match: match,
		})
	}

	if !out.HasMoreIssues && p.IssueOffset == 0 {
		out.IssueCount = len(out.Issues)
		return out, nil
	}
	var counted int
	if err := s.db.QueryRow(ctx, searchScopeSQL+`
		SELECT count(*) FROM (SELECT 1 `+searchIssueFromSQL+` LIMIT `+strconv.Itoa(SearchCountCap+1)+`) capped
	`, countArgs...).Scan(&counted); err != nil {
		// defensive: only a DB outage fails here
		return SearchResults{}, err
	}
	out.IssueCount = min(counted, SearchCountCap)
	out.IssueCountCapped = counted > SearchCountCap
	return out, nil
}

// searchProjects ranks the projects in scope: exact key, key prefix, name
// prefix, name contains every term.
func (s *Store) searchProjects(ctx context.Context, scopeArgs []any, lowered string, contains []string, limit int) ([]SearchProjectHit, error) {
	keyPattern := likePattern(lowered) + "%"
	rows, err := s.db.Query(ctx, searchScopeSQL+`
		SELECT s.id, s.owner_id, s.username, s.key, s.name, s.description, s.image_object_id,
		       s.image_thumbnail_object_id, s.sprints_enabled, s.created_at, s.updated_at,
		       CASE
		           WHEN lower(s.key) = $5::text THEN 0
		           WHEN lower(s.key) LIKE $6::text THEN 1
		           WHEN lower(s.name) LIKE $6::text THEN 2
		           ELSE 3
		       END AS tier
		FROM scope s
		WHERE lower(s.key) LIKE $6::text OR lower(s.name) LIKE ALL($7::text[])
		ORDER BY tier, s.name, s.id
		LIMIT $8
	`, append(append([]any{}, scopeArgs...), lowered, keyPattern, contains, limit)...)
	if err != nil {
		// defensive: only a DB outage fails here
		return nil, err
	}
	defer rows.Close()
	out := []SearchProjectHit{}
	for rows.Next() {
		var tier int
		pr, err := scanProject(extraScanner{rows: rows, extra: []any{&tier}})
		if err != nil {
			// defensive: only a DB outage fails here
			return nil, err
		}
		match := SearchMatchName
		if tier <= 1 {
			match = SearchMatchKey
		}
		out = append(out, SearchProjectHit{Project: pr, Match: match})
	}
	return out, rows.Err()
}

// extraScanner lets scanIssue and scanProject read a row that carries extra
// trailing columns after the ones they know.
type extraScanner struct {
	rows  interface{ Scan(dest ...any) error }
	extra []any
}

func (e extraScanner) Scan(dest ...any) error {
	return e.rows.Scan(append(dest, e.extra...)...)
}
