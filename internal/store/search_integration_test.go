package store_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
	"github.com/bradleymackey/track-slash/internal/testutil"
)

type searchEnv struct {
	ctx   context.Context
	pool  *pgxpool.Pool
	store *store.Store
}

func newSearchEnv(t *testing.T) *searchEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	db := testutil.NewMigratedDatabase(t)
	return &searchEnv{ctx: ctx, pool: db.Pool, store: store.New(db.Pool)}
}

func (e *searchEnv) user(t *testing.T, name string) model.User {
	t.Helper()
	u, err := e.store.CreateUserProfile(e.ctx, name, name+"@example.com", name)
	if err != nil {
		t.Fatalf("CreateUserProfile %s: %v", name, err)
	}
	return u
}

func (e *searchEnv) project(t *testing.T, owner model.User, key, name string) model.Project {
	t.Helper()
	p, err := e.store.CreateProjectForUser(e.ctx, owner.ID, key, name, "")
	if err != nil {
		t.Fatalf("CreateProjectForUser %s: %v", key, err)
	}
	return p
}

func (e *searchEnv) issue(t *testing.T, owner model.User, projectID uuid.UUID, title string) model.Issue {
	t.Helper()
	iss, err := e.store.CreateIssue(store.WithActor(e.ctx, owner.ID), store.CreateIssueParams{ProjectID: projectID, Title: title})
	if err != nil {
		t.Fatalf("CreateIssue %q: %v", title, err)
	}
	return iss
}

func (e *searchEnv) privateIssue(t *testing.T, owner model.User, projectID uuid.UUID, title string) model.Issue {
	t.Helper()
	iss, err := e.store.CreateIssue(store.WithActor(e.ctx, owner.ID), store.CreateIssueParams{ProjectID: projectID, Title: title, Private: true})
	if err != nil {
		t.Fatalf("CreateIssue private %q: %v", title, err)
	}
	return iss
}

func (e *searchEnv) member(t *testing.T, projectID uuid.UUID, u model.User) {
	t.Helper()
	if _, err := e.store.GrantProjectAccess(e.ctx, projectID, u.ID); err != nil {
		t.Fatalf("GrantProjectAccess: %v", err)
	}
}

func (e *searchEnv) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func (e *searchEnv) search(t *testing.T, p store.SearchParams) store.SearchResults {
	t.Helper()
	res, err := e.store.Search(e.ctx, p)
	if err != nil {
		t.Fatalf("Search(%+v): %v", p, err)
	}
	return res
}

func searchTitles(res store.SearchResults) []string {
	out := []string{}
	for _, h := range res.Issues {
		out = append(out, h.Issue.Title)
	}
	return out
}

func searchProjectKeys(res store.SearchResults) []string {
	out := []string{}
	for _, h := range res.Projects {
		out = append(out, h.Project.OwnerUsername+"/"+h.Project.Key)
	}
	return out
}

func wantTitles(t *testing.T, res store.SearchResults, want ...string) {
	t.Helper()
	got := searchTitles(res)
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("titles = %q, want %q", got, want)
	}
}

func TestSearchRankingTiers(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "tierowner")
	p := e.project(t, owner, "ALPHA", "Alpha")
	// Created in reverse tier order, so only the ranking can sort them.
	e.issue(t, owner, p.ID, "Relogin flow")
	e.issue(t, owner, p.ID, "Fix login")
	e.issue(t, owner, p.ID, "Login page broken")
	e.issue(t, owner, p.ID, "LOGIN")
	e.issue(t, owner, p.ID, "unrelated")
	uid := owner.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "  login  "})
	wantTitles(t, res, "LOGIN", "Login page broken", "Fix login", "Relogin flow")
	for _, h := range res.Issues {
		if h.Match != store.SearchMatchTitle || h.ProjectOwner != "tierowner" || h.ProjectKey != "ALPHA" || h.ProjectName != "Alpha" {
			t.Fatalf("hit = %+v", h)
		}
		if h.Issue.Tags == nil {
			t.Fatalf("issue not hydrated: %+v", h.Issue)
		}
	}
	if res.IssueCount != 4 || res.IssueCountCapped || res.HasMoreIssues {
		t.Fatalf("count = %d capped=%v more=%v", res.IssueCount, res.IssueCountCapped, res.HasMoreIssues)
	}
}

func TestSearchExactKeyOutranksTitleMatches(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "keyowner")
	p := e.project(t, owner, "ALPHA", "Alpha")
	e.issue(t, owner, p.ID, "alpha-2 title match")
	e.issue(t, owner, p.ID, "second")
	e.issue(t, owner, p.ID, "alpha-2")
	uid := owner.ID
	for _, q := range []string{"alpha-2", "ALPHA - 2", "Alpha -2", "alpha- 2"} {
		res := e.search(t, store.SearchParams{UserID: &uid, Query: q})
		if len(res.Issues) == 0 || res.Issues[0].Issue.Title != "second" || res.Issues[0].Match != store.SearchMatchKey {
			t.Fatalf("q=%q first hit = %+v", q, res.Issues)
		}
	}
	// "alpha-2" as a query also ranks the exact-title issue next (tier 1), then the prefix one.
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "alpha-2"})
	wantTitles(t, res, "second", "alpha-2", "alpha-2 title match")
	if res.Issues[1].Match != store.SearchMatchTitle {
		t.Fatalf("match = %q", res.Issues[1].Match)
	}
	// A key that names no issue falls back to titles.
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "alpha-99"})
	wantTitles(t, res)
}

func TestSearchKeyMatchesEveryOwnerSharingTheKey(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	a := e.user(t, "ownera")
	b := e.user(t, "ownerb")
	pa := e.project(t, a, "SHARED", "Shared A")
	pb := e.project(t, b, "SHARED", "Shared B")
	e.member(t, pb.ID, a)
	e.issue(t, a, pa.ID, "in a")
	e.issue(t, b, pb.ID, "in b")
	other := e.user(t, "ownerc")
	pc := e.project(t, other, "SHARED", "Shared C")
	e.issue(t, other, pc.ID, "in c, not mine")
	uid := a.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "shared-1"})
	if len(res.Issues) != 2 || res.Issues[0].Match != store.SearchMatchKey || res.Issues[1].Match != store.SearchMatchKey {
		t.Fatalf("hits = %+v", res.Issues)
	}
	owners := []string{res.Issues[0].ProjectOwner, res.Issues[1].ProjectOwner}
	if !(contains(owners, "ownera") && contains(owners, "ownerb")) {
		t.Fatalf("owners = %v", owners)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestSearchBareNumberOnlyMatchesTheExtraProject(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	me := e.user(t, "numme")
	other := e.user(t, "numother")
	mine := e.project(t, me, "MINE", "Mine")
	e.issue(t, me, mine.ID, "mine one")
	e.issue(t, me, mine.ID, "mine two")
	extra := e.project(t, other, "EXTRA", "Extra")
	e.issue(t, other, extra.ID, "extra one")
	e.issue(t, other, extra.ID, "extra two")
	uid := me.ID
	scope := &store.SearchProjectScope{ID: extra.ID}
	for _, q := range []string{"2", "#2"} {
		res := e.search(t, store.SearchParams{UserID: &uid, Query: q, Extra: scope})
		wantTitles(t, res, "extra two")
		if res.Issues[0].Match != store.SearchMatchKey {
			t.Fatalf("match = %q", res.Issues[0].Match)
		}
	}
	// Without Extra a bare number matches only titles that hold it.
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "#2"})
	wantTitles(t, res)
}

func TestSearchTieOrder(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	me := e.user(t, "tieme")
	other := e.user(t, "tieother")
	mine := e.project(t, me, "MINE", "Mine")
	extra := e.project(t, other, "EXTRA", "Extra")
	done := e.issue(t, me, mine.ID, "task done")
	old := e.issue(t, me, mine.ID, "task old")
	fresh := e.issue(t, me, mine.ID, "task fresh")
	progress := e.issue(t, me, mine.ID, "task progress")
	inExtra := e.issue(t, other, extra.ID, "task in extra")
	e.exec(t, `UPDATE issues SET status = 'done' WHERE id = $1`, done.ID)
	e.exec(t, `UPDATE issues SET status = 'in_progress', updated_at = now() - interval '5 days' WHERE id = $1`, progress.ID)
	e.exec(t, `UPDATE issues SET updated_at = now() - interval '2 days' WHERE id = $1`, old.ID)
	e.exec(t, `UPDATE issues SET updated_at = now() - interval '1 days' WHERE id = $1`, fresh.ID)
	e.exec(t, `UPDATE issues SET updated_at = now() - interval '9 days' WHERE id = $1`, inExtra.ID)
	// Same tier (title contains "task"... all start-with-word, tier 3): extra first, open work
	// before done, then newest first.
	uid := me.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "task", Extra: &store.SearchProjectScope{ID: extra.ID}})
	wantTitles(t, res, "task in extra", "task fresh", "task old", "task progress", "task done")
	// Equal in every rank: id breaks the tie, so the order is stable.
	e.exec(t, `UPDATE issues SET status = 'todo', updated_at = '2020-01-01' WHERE project_id = $1`, mine.ID)
	first := searchTitles(e.search(t, store.SearchParams{UserID: &uid, Query: "task"}))
	second := searchTitles(e.search(t, store.SearchParams{UserID: &uid, Query: "task"}))
	if !reflect.DeepEqual(first, second) || len(first) != 4 {
		t.Fatalf("unstable order: %q vs %q", first, second)
	}
}

func TestSearchMultiTermAndWildcardsAreLiteral(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "termowner")
	p := e.project(t, owner, "TERMS", "Terms")
	e.issue(t, owner, p.ID, "Fix the login bug")
	e.issue(t, owner, p.ID, "Fix only")
	e.issue(t, owner, p.ID, "100% done")
	e.issue(t, owner, p.ID, "100x done")
	e.issue(t, owner, p.ID, "snake_case name")
	e.issue(t, owner, p.ID, "snakeXcase name")
	e.issue(t, owner, p.ID, `back\slash`)
	e.issue(t, owner, p.ID, "regex a.b (c)")
	e.issue(t, owner, p.ID, "regex aXb c")
	uid := owner.ID
	run := func(q string, want ...string) {
		t.Helper()
		wantTitles(t, e.search(t, store.SearchParams{UserID: &uid, Query: q}), want...)
	}
	run("bug FIX", "Fix the login bug")
	run("fix   LOGIN", "Fix the login bug")
	run("100%", "100% done")
	run("_case", "snake_case name")
	run("snake_", "snake_case name")
	run(`\`, `back\slash`)
	run("%", "100% done")
	run("a.b", "regex a.b (c)")
	run("(c)", "regex a.b (c)")
	// A query of nine words keeps eight terms; the last holds the rest.
	e.issue(t, owner, p.ID, "one two three four five six seven eight nine")
	run("one two three four five six seven eight nine", "one two three four five six seven eight nine")
	run("one two three four five six seven nine eight")
}

func TestSearchMemberPrivateAndExtraPrivate(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "privowner")
	member := e.user(t, "privmember")
	stranger := e.user(t, "privstranger")
	p := e.project(t, owner, "PRIV", "Priv")
	e.member(t, p.ID, member)
	e.issue(t, owner, p.ID, "secret open")
	e.privateIssue(t, owner, p.ID, "secret hidden")
	mid, oid, sid := member.ID, owner.ID, stranger.ID
	wantTitles(t, e.search(t, store.SearchParams{UserID: &mid, Query: "secret"}), "secret hidden", "secret open")
	wantTitles(t, e.search(t, store.SearchParams{UserID: &oid, Query: "secret"}), "secret hidden", "secret open")
	// A caller who is not a member sees only what Extra allows, in the list and the count.
	res := e.search(t, store.SearchParams{UserID: &sid, Query: "secret", Extra: &store.SearchProjectScope{ID: p.ID}})
	wantTitles(t, res, "secret open")
	if res.IssueCount != 1 {
		t.Fatalf("count = %d", res.IssueCount)
	}
	res = e.search(t, store.SearchParams{UserID: &sid, Query: "secret", Extra: &store.SearchProjectScope{ID: p.ID, IncludePrivate: true}})
	wantTitles(t, res, "secret hidden", "secret open")
	// A private issue is never reached through its key by a reader who may not read it.
	res = e.search(t, store.SearchParams{UserID: &sid, Query: "PRIV-2", Extra: &store.SearchProjectScope{ID: p.ID}})
	wantTitles(t, res)
	res = e.search(t, store.SearchParams{UserID: &sid, Query: "2", Extra: &store.SearchProjectScope{ID: p.ID}})
	wantTitles(t, res)
	// A member who is also Extra keeps private issues even when Extra excludes them.
	res = e.search(t, store.SearchParams{UserID: &mid, Query: "secret", Extra: &store.SearchProjectScope{ID: p.ID}})
	wantTitles(t, res, "secret hidden", "secret open")
}

func TestSearchRemovedBlockedAndUnrelatedGetNothing(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "gateowner")
	member := e.user(t, "gatemember")
	blocked := e.user(t, "gateblocked")
	reader := e.user(t, "gatereader")
	p := e.project(t, owner, "GATE", "Gate")
	e.member(t, p.ID, member)
	e.member(t, p.ID, blocked)
	e.issue(t, owner, p.ID, "gate work")
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, p.ID, model.ProjectAccessPublic); err != nil {
		t.Fatal(err)
	}
	mid, bid, rid := member.ID, blocked.ID, reader.ID
	wantTitles(t, e.search(t, store.SearchParams{UserID: &mid, Query: "gate"}), "gate work")
	// A public project the reader isn't a member of is link-only: no Extra, no results.
	wantTitles(t, e.search(t, store.SearchParams{UserID: &rid, Query: "gate", ProjectLimit: 5}))
	res := e.search(t, store.SearchParams{UserID: &rid, Query: "gate", ProjectLimit: 5})
	if len(res.Projects) != 0 {
		t.Fatalf("projects = %v", searchProjectKeys(res))
	}
	// A blocked member row is ignored.
	e.exec(t, `INSERT INTO project_user_blocks (project_id, user_id, created_by_id) VALUES ($1, $2, $3)`, p.ID, blocked.ID, owner.ID)
	res = e.search(t, store.SearchParams{UserID: &bid, Query: "gate", ProjectLimit: 5})
	if len(res.Issues) != 0 || len(res.Projects) != 0 {
		t.Fatalf("blocked member got %+v", res)
	}
	// A removed member loses the project.
	if err := e.store.RevokeProjectAccess(e.ctx, p.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	wantTitles(t, e.search(t, store.SearchParams{UserID: &mid, Query: "gate"}))
}

func TestSearchLeavesOutDeletedThings(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	me := e.user(t, "delme")
	gone := e.user(t, "delgone")
	mine := e.project(t, me, "MINE", "Mine thing")
	e.issue(t, me, mine.ID, "thing keep")
	dead := e.issue(t, me, mine.ID, "thing dead")
	if err := e.store.DeleteIssue(store.WithActor(e.ctx, me.ID), dead.ID); err != nil {
		t.Fatal(err)
	}
	doomed := e.project(t, me, "DOOM", "Doomed thing")
	e.issue(t, me, doomed.ID, "thing doomed")
	if err := e.store.DeleteProject(store.WithActor(e.ctx, me.ID), doomed.ID); err != nil {
		t.Fatal(err)
	}
	orphan := e.project(t, gone, "ORPH", "Orphan thing")
	e.member(t, orphan.ID, me)
	e.issue(t, gone, orphan.ID, "thing orphan")
	uid := me.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "thing", ProjectLimit: 10})
	wantTitles(t, res, "thing orphan", "thing keep")
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"delme/MINE", "delgone/ORPH"}) {
		t.Fatalf("projects = %v", got)
	}
	if err := e.store.DeleteUser(e.ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "thing", ProjectLimit: 10})
	wantTitles(t, res, "thing keep")
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"delme/MINE"}) {
		t.Fatalf("projects = %v", got)
	}
	// Nor through Extra.
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "thing", Extra: &store.SearchProjectScope{ID: doomed.ID}})
	wantTitles(t, res, "thing keep")
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "thing", Extra: &store.SearchProjectScope{ID: orphan.ID}, OnlyExtra: true})
	wantTitles(t, res)
}

func TestSearchFindsSubIssues(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "subowner")
	p := e.project(t, owner, "SUB", "Sub")
	parent := e.issue(t, owner, p.ID, "parent task")
	child, err := e.store.CreateSubIssue(store.WithActor(e.ctx, owner.ID), store.CreateSubIssueParams{ParentIssueID: parent.ID, Title: "child needle"})
	if err != nil {
		t.Fatal(err)
	}
	uid := owner.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "needle"})
	if len(res.Issues) != 1 || res.Issues[0].Issue.ID != child.ID || res.Issues[0].Issue.ParentIssueID == nil {
		t.Fatalf("hits = %+v", res.Issues)
	}
	res = e.search(t, store.SearchParams{UserID: &uid, Query: child.Identifier})
	if len(res.Issues) != 1 || res.Issues[0].Match != store.SearchMatchKey {
		t.Fatalf("by key = %+v", res.Issues)
	}
}

func TestSearchPagingAndCount(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "pageowner")
	p := e.project(t, owner, "PAGE", "Page")
	for i := 0; i < 5; i++ {
		e.issue(t, owner, p.ID, "paged "+strings.Repeat("x", i))
	}
	e.exec(t, `UPDATE issues SET updated_at = now() - (number || ' hours')::interval WHERE project_id = $1`, p.ID)
	uid := owner.ID
	run := func(limit, offset int) store.SearchResults {
		return e.search(t, store.SearchParams{UserID: &uid, Query: "paged", IssueLimit: limit, IssueOffset: offset})
	}
	res := run(2, 0)
	if !res.HasMoreIssues || res.IssueCount != 5 || len(res.Issues) != 2 {
		t.Fatalf("page 1 = %+v", res)
	}
	res = run(2, 4)
	if res.HasMoreIssues || res.IssueCount != 5 || len(res.Issues) != 1 {
		t.Fatalf("page 3 = %+v", res)
	}
	res = run(2, 10)
	if res.HasMoreIssues || res.IssueCount != 5 || len(res.Issues) != 0 {
		t.Fatalf("past the end = %+v", res)
	}
	res = run(0, 0) // default limit
	if len(res.Issues) != 5 || res.IssueCount != 5 {
		t.Fatalf("default = %+v", res)
	}
}

func TestSearchCountCaps(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "capowner")
	p := e.project(t, owner, "CAP", "Cap")
	e.exec(t, `INSERT INTO issues (project_id, number, title) SELECT $1, g, 'bulk ' || g FROM generate_series(1, 1001) g`, p.ID)
	uid := owner.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "bulk", IssueLimit: 5})
	if res.IssueCount != store.SearchCountCap || !res.IssueCountCapped || !res.HasMoreIssues || len(res.Issues) != 5 {
		t.Fatalf("capped = count %d capped %v more %v len %d", res.IssueCount, res.IssueCountCapped, res.HasMoreIssues, len(res.Issues))
	}
	e.exec(t, `DELETE FROM issues WHERE project_id = $1 AND number > 1000`, p.ID)
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "bulk", IssueLimit: 5})
	if res.IssueCount != 1000 || res.IssueCountCapped {
		t.Fatalf("exactly the cap = count %d capped %v", res.IssueCount, res.IssueCountCapped)
	}
}

func TestSearchValidation(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	uid := uuid.New()
	long := strings.Repeat("é", 101)
	cases := []store.SearchParams{
		{UserID: &uid, Query: ""},
		{UserID: &uid, Query: "   "},
		{UserID: &uid, Query: long},
		{UserID: &uid, Query: "x", IssueLimit: -1},
		{UserID: &uid, Query: "x", IssueLimit: 51},
		{UserID: &uid, Query: "x", IssueOffset: -1},
		{UserID: &uid, Query: "x", IssueOffset: 501},
		{UserID: &uid, Query: "x", ProjectLimit: -1},
		{UserID: &uid, Query: "x", ProjectLimit: 11},
	}
	for _, p := range cases {
		if _, err := e.store.Search(e.ctx, p); !errors.Is(err, store.ErrInvalidSearch) {
			t.Fatalf("Search(%+v) err = %v", p, err)
		}
	}
	if q, err := store.NormalizeSearchQuery("\t a \n b  "); err != nil || q != "a b" {
		t.Fatalf("normalize = %q, %v", q, err)
	}
	if _, err := store.NormalizeSearchQuery(strings.Repeat("é", 100)); err != nil {
		t.Fatalf("100 runes: %v", err)
	}
	// Bounds are inclusive.
	if _, err := e.store.Search(e.ctx, store.SearchParams{UserID: &uid, Query: "x", IssueLimit: 50, IssueOffset: 500, ProjectLimit: 10}); err != nil {
		t.Fatalf("max bounds: %v", err)
	}
}

func TestSearchSignedOutAndOnlyExtra(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	owner := e.user(t, "soowner")
	other := e.user(t, "soother")
	mine := e.project(t, owner, "MINE", "Mine")
	e.issue(t, owner, mine.ID, "common mine")
	pub := e.project(t, other, "PUB", "Common hub")
	e.issue(t, other, pub.ID, "common public")
	e.privateIssue(t, other, pub.ID, "common secret")
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, pub.ID, model.ProjectAccessPublic); err != nil {
		t.Fatal(err)
	}
	scope := &store.SearchProjectScope{ID: pub.ID}
	// Signed out and no Extra: nothing, whatever the project mode.
	res := e.search(t, store.SearchParams{Query: "common", ProjectLimit: 5})
	if len(res.Issues) != 0 || len(res.Projects) != 0 || res.IssueCount != 0 {
		t.Fatalf("signed out = %+v", res)
	}
	// Signed out with Extra: that project, public issues only.
	res = e.search(t, store.SearchParams{Query: "common", Extra: scope, ProjectLimit: 5})
	wantTitles(t, res, "common public")
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"soother/PUB"}) {
		t.Fatalf("projects = %v", got)
	}
	// OnlyExtra drops the caller's own projects; with no Extra it returns nothing.
	uid := owner.ID
	wantTitles(t, e.search(t, store.SearchParams{UserID: &uid, Query: "common", Extra: scope}), "common public", "common mine")
	wantTitles(t, e.search(t, store.SearchParams{UserID: &uid, Query: "common", Extra: scope, OnlyExtra: true}), "common public")
	wantTitles(t, e.search(t, store.SearchParams{UserID: &uid, Query: "common", OnlyExtra: true}))
	// IncludePrivate opens the private issue to a reader the caller vouched for.
	res = e.search(t, store.SearchParams{Query: "common", Extra: &store.SearchProjectScope{ID: pub.ID, IncludePrivate: true}})
	wantTitles(t, res, "common secret", "common public")
}

func TestSearchProjectHits(t *testing.T) {
	t.Parallel()
	e := newSearchEnv(t)
	me := e.user(t, "projme")
	other := e.user(t, "projother")
	e.project(t, me, "ZED", "Alpha team")
	e.project(t, me, "ZEDS", "Beta")
	e.project(t, me, "QQ", "Zed notes")
	e.project(t, me, "RR", "Notes on zed things")
	e.project(t, me, "SS", "Nothing")
	hidden := e.project(t, other, "ZEDX", "Zed hidden")
	uid := me.ID
	res := e.search(t, store.SearchParams{UserID: &uid, Query: "zed", ProjectLimit: 10})
	// exact key, key prefix, name prefix, name contains
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"projme/ZED", "projme/ZEDS", "projme/QQ", "projme/RR"}) {
		t.Fatalf("projects = %v", got)
	}
	wantMatch := []string{store.SearchMatchKey, store.SearchMatchKey, store.SearchMatchName, store.SearchMatchName}
	for i, h := range res.Projects {
		if h.Match != wantMatch[i] || h.Project.Name == "" || h.Project.OwnerUsername != "projme" {
			t.Fatalf("hit %d = %+v", i, h)
		}
	}
	// Limit trims; zero returns no project hits.
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "zed", ProjectLimit: 2})
	if got := searchProjectKeys(res); len(got) != 2 {
		t.Fatalf("limited = %v", got)
	}
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "zed"})
	if len(res.Projects) != 0 {
		t.Fatalf("no limit = %v", searchProjectKeys(res))
	}
	// A project reached through Extra is a hit too, and two names tie by name.
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "zed", ProjectLimit: 10, Extra: &store.SearchProjectScope{ID: hidden.ID}, OnlyExtra: true})
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"projother/ZEDX"}) {
		t.Fatalf("extra = %v", got)
	}
	// Words of a name match in any order.
	res = e.search(t, store.SearchParams{UserID: &uid, Query: "things zed", ProjectLimit: 10})
	if got := searchProjectKeys(res); !reflect.DeepEqual(got, []string{"projme/RR"}) {
		t.Fatalf("terms = %v", got)
	}
}
