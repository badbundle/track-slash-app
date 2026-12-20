package server_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

func (e *httpEnv) searchIssue(t *testing.T, title string, private bool) model.Issue {
	t.Helper()
	issue, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: title, Private: private})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	return issue
}

// uiSearchGet fetches a search route and returns its status, headers and body.
func (e *httpEnv) uiSearchGet(t *testing.T, path, token string, htmx bool) (int, http.Header, string) {
	t.Helper()
	headers := map[string]string{}
	if htmx {
		headers["HX-Request"] = "true"
	}
	res := e.uiDoNoRedirectWithHeaders(t, http.MethodGet, path, token, nil, headers)
	defer res.Body.Close()
	return res.StatusCode, res.Header, readBody(t, res)
}

func (e *httpEnv) mustUISearch(t *testing.T, path, token string, htmx bool) string {
	t.Helper()
	code, headers, body := e.uiSearchGet(t, path, token, htmx)
	if code != http.StatusOK {
		t.Fatalf("GET %s code = %d body = %s", path, code, body)
	}
	if got := headers.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("GET %s Cache-Control = %q, want no-store", path, got)
	}
	return body
}

// finderOptionRefs lists the issue identifiers of a palette's issue options
// in order.
func finderOptionRefs(body string) []string {
	var refs []string
	for _, part := range strings.Split(body, `data-finder-option href="`)[1:] {
		href := part[:strings.Index(part, `"`)]
		if i := strings.Index(href, "/issues/"); i >= 0 {
			refs = append(refs, href[i+len("/issues/"):])
		}
	}
	return refs
}

// finderPanelHTML is the results page's own section, without the palette
// dialog the shell also renders.
func finderPanelHTML(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, "<section data-finder-panel")
	if start < 0 {
		t.Fatalf("results page missing: %s", body)
	}
	end := strings.Index(body[start:], "</section>")
	if end < 0 {
		t.Fatalf("results page unterminated: %s", body[start:])
	}
	return body[start : start+end]
}

func TestUISearchTriggerIsOneLinkOutsideMain(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, token := e.mustProjectMemberToken(t, "ui-search-trigger")
	issue := e.searchIssue(t, "Trigger issue", false)

	me := e.uiGet(t, "/me", token)
	for marker, want := range map[string]int{
		`data-finder-trigger`:                             1,
		`data-finder-app-bar-trigger`:                     1,
		`<dialog id="search-palette"`:                     1,
		`data-finder-shortcut`:                            1,
		`<div data-main-scroll`:                           1,
		`<main id="main" hx-history-elt class="min-w-0">`: 1,
	} {
		if got := strings.Count(me, marker); got != want {
			t.Fatalf("/me has %d of %q, want %d", got, marker, want)
		}
	}
	if !strings.Contains(me, `<a href="/search" data-finder-open data-finder-trigger`) {
		t.Fatalf("/me trigger should open /search: %s", me)
	}
	if strings.Index(me, "data-finder-trigger") > strings.Index(me, `<main id="main"`) {
		t.Fatalf("trigger must sit outside #main so navigation never swaps it")
	}

	// A project page links its own search, and its root names it for app.js.
	projectSearch := e.projectPath() + "/search"
	project := e.uiGet(t, e.projectPath()+"/all", token)
	if !strings.Contains(project, `<a href="`+projectSearch+`" data-finder-open data-finder-trigger`) {
		t.Fatalf("project trigger should open the project's search: %s", project)
	}
	if !strings.Contains(project, `data-finder-scope="`+projectSearch+`" data-finder-key="`+e.projKey+`"`) {
		t.Fatalf("project root should name its search scope: %s", project)
	}

	// An htmx panel carries the scope on its root but no second trigger.
	panel := e.issuePanelHTMX(t, issue, token)
	if !strings.Contains(panel, `data-finder-scope="`+projectSearch+`"`) {
		t.Fatalf("issue panel should name its search scope: %s", panel)
	}
	if strings.Contains(panel, "data-finder-trigger") || strings.Contains(panel, "search-palette") {
		t.Fatalf("panel must not repeat the trigger or palette: %s", panel)
	}
}

func TestUISearchPaletteRanksKeysAndOffersAll(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, token := e.mustProjectMemberToken(t, "ui-search-palette")
	first := e.searchIssue(t, "Login screen polish", false)
	second := e.searchIssue(t, "Fix login redirect", false)
	e.searchIssue(t, "Unrelated chore", false)

	body := e.mustUISearch(t, "/search/palette?q=login", token, true)
	if strings.Contains(body, "<html") {
		t.Fatalf("palette must answer with a fragment: %s", body)
	}
	refs := finderOptionRefs(body)
	if len(refs) != 2 {
		t.Fatalf("login options = %v, want two issues: %s", refs, body)
	}
	if !strings.Contains(body, `role="listbox"`) || !strings.Contains(body, `role="option"`) {
		t.Fatalf("palette should be a listbox of options: %s", body)
	}
	if !strings.Contains(body, `data-finder-all href="/search?q=login"`) || !strings.Contains(body, `hx-get="/search/panel?q=login"`) {
		t.Fatalf("palette should link every result: %s", body)
	}
	if !strings.Contains(body, `data-finder-count="3"`) || !strings.Contains(body, `data-finder-status-text="2 issues"`) {
		t.Fatalf("palette should count its options and say how many matched: %s", body)
	}
	if !strings.Contains(body, ">http-test</span>") {
		t.Fatalf("cross-project results should name each issue's project: %s", body)
	}

	// An exact key ranks first.
	body = e.mustUISearch(t, "/search/palette?q="+url.QueryEscape(strings.ToLower(second.Identifier)), token, true)
	if refs := finderOptionRefs(body); len(refs) == 0 || refs[0] != second.Identifier {
		t.Fatalf("exact key %s should rank first, got %v", second.Identifier, refs)
	}

	body = e.mustUISearch(t, "/search/palette?q=nothing-like-this", token, true)
	if !strings.Contains(body, "data-finder-empty") || !strings.Contains(body, `data-finder-status-text="No results"`) || strings.Contains(body, "data-finder-all") {
		t.Fatalf("no match should say so without a See all row: %s", body)
	}

	body = e.mustUISearch(t, "/search/palette?q="+strings.Repeat("a", store.SearchQueryMaxRunes+1), token, true)
	if !strings.Contains(body, "data-finder-error") || !strings.Contains(body, "Search for 100 characters or fewer.") {
		t.Fatalf("an over-long query should explain the limit: %s", body)
	}

	// Before anything is typed the palette offers recent issues and a hint.
	body = e.mustUISearch(t, "/search/palette?q=", token, true)
	if strings.Contains(body, "Recent") || !strings.Contains(body, "data-finder-hint") {
		t.Fatalf("no recents yet, only the hint: %s", body)
	}
	e.uiGet(t, "/"+e.ownerUsername+"/issues/"+first.Identifier, token)
	body = e.mustUISearch(t, "/search/palette?q=+", token, true)
	if refs := finderOptionRefs(body); len(refs) != 1 || refs[0] != first.Identifier || !strings.Contains(body, ">Recent</h3>") {
		t.Fatalf("recent issues = %v: %s", refs, body)
	}
	if !strings.Contains(body, `data-finder-status-text="1 recent issue"`) {
		t.Fatalf("recents should be announced: %s", body)
	}
}

func TestUISearchProjectScopeAndPermissions(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, memberToken := e.mustProjectMemberToken(t, "ui-search-member")
	_, outsiderToken := e.mustUserToken(t, "ui-search-outsider")
	open := e.searchIssue(t, "Payment retry open", false)
	private := e.searchIssue(t, "Payment retry private", true)
	projectSearch := e.projectPath() + "/search"

	// A member sees the private issue; scope=project keeps to the project and
	// drops the project names from each row.
	body := e.mustUISearch(t, projectSearch+"/palette?q=payment&scope=project", memberToken, true)
	if refs := finderOptionRefs(body); len(refs) != 2 {
		t.Fatalf("member project search = %v: %s", refs, body)
	}
	if strings.Contains(body, ">http-test</span>") {
		t.Fatalf("a project-only search should not repeat the project name: %s", body)
	}
	if !strings.Contains(body, `data-finder-all href="`+projectSearch+`?q=payment&amp;scope=project"`) {
		t.Fatalf("See all should keep the scope: %s", body)
	}

	// A private project is closed to an outsider, signed in or not.
	if code, _, body := e.uiSearchGet(t, projectSearch+"?q=payment", outsiderToken, false); code != http.StatusForbidden {
		t.Fatalf("outsider on private project search code = %d body = %s", code, body)
	}
	res := e.uiDoNoRedirect(t, http.MethodGet, projectSearch+"?q=payment", "", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login?next=") {
		t.Fatalf("anonymous private project search code = %d location = %q", res.StatusCode, res.Header.Get("Location"))
	}
	// Searching everywhere never reaches a project the outsider can't read.
	body = e.mustUISearch(t, "/search?q=payment", outsiderToken, false)
	if refs := finderOptionRefs(body); len(refs) != 0 || strings.Contains(body, open.Identifier) {
		t.Fatalf("outsider global search leaked a private project: %s", body)
	}

	if _, err := e.store.UpdateProjectAccessMode(e.ctx, e.projectID, model.ProjectAccessPublic); err != nil {
		t.Fatalf("UpdateProjectAccessMode: %v", err)
	}
	// A public project opened by link joins an outsider's search, without its
	// private issues.
	body = e.mustUISearch(t, projectSearch+"?q=payment&scope=all", outsiderToken, false)
	if !strings.Contains(body, open.Identifier) || strings.Contains(body, private.Identifier) {
		t.Fatalf("outsider public search should show only the open issue: %s", body)
	}
	if panel := finderPanelHTML(t, body); !strings.Contains(panel, `name="scope" value="all" checked`) || !strings.Contains(panel, ">All projects</span>") {
		t.Fatalf("signed-in project search should offer both scopes: %s", panel)
	}
	// The public project stays link-only: searching everywhere doesn't name it.
	body = e.mustUISearch(t, "/search?q=payment", outsiderToken, false)
	if strings.Contains(body, open.Identifier) {
		t.Fatalf("global search must not list a public project the outsider only opened by link: %s", body)
	}

	// A signed-out visitor searches the public project alone, and their trigger
	// names it.
	body = e.mustUISearch(t, projectSearch+"?q=payment&scope=all", "", false)
	if !strings.Contains(body, open.Identifier) || strings.Contains(body, private.Identifier) {
		t.Fatalf("anonymous public search: %s", body)
	}
	if panel := finderPanelHTML(t, body); strings.Contains(panel, `name="scope"`) {
		t.Fatalf("anonymous results page must not offer a scope: %s", panel)
	}
	if !strings.Contains(body, `data-finder-label class="sr-only lg:not-sr-only lg:min-w-0 lg:flex-1 lg:truncate">Search `+e.projKey+`</span>`) {
		t.Fatalf("anonymous trigger should name the project: %s", body)
	}
	body = e.mustUISearch(t, projectSearch+"/palette?q=payment", "", true)
	if refs := finderOptionRefs(body); len(refs) != 1 || refs[0] != open.Identifier {
		t.Fatalf("anonymous palette = %v: %s", refs, body)
	}
	// Anywhere else, a signed-out visitor has nothing to search.
	res = e.uiDoNoRedirect(t, http.MethodGet, "/search?q=payment", "", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("anonymous /search code = %d", res.StatusCode)
	}
}

func TestUISearchResultsPagePagesWithoutScript(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, token := e.mustProjectMemberToken(t, "ui-search-pages")
	for i := 0; i < 23; i++ {
		e.searchIssue(t, "Paged widget "+strconv.Itoa(i), false)
	}

	empty := e.mustUISearch(t, "/search", token, false)
	if !strings.Contains(empty, `<form action="/search" method="get" role="search"`) || !strings.Contains(empty, "data-finder-hint") {
		t.Fatalf("empty results page should be a plain form with a hint: %s", empty)
	}
	if !strings.Contains(empty, `data-sidebar-view="search"`) {
		t.Fatalf("results page should mark its sidebar view: %s", empty)
	}

	page := e.mustUISearch(t, "/search?q=widget", token, false)
	if !strings.Contains(page, `value="widget"`) || !strings.Contains(page, "23 issues for “widget” · showing 1–20.") {
		t.Fatalf("first page summary: %s", page)
	}
	if strings.Count(page, "data-issue-summary-row") != 20 {
		t.Fatalf("first page should list 20 issues: %s", page)
	}
	if !strings.Contains(page, `href="/search?offset=20&amp;q=widget"`) || !strings.Contains(page, `hx-get="/search/panel?offset=20&amp;q=widget"`) || strings.Contains(page, ">Previous") {
		t.Fatalf("first page should link only to the next: %s", page)
	}

	next := e.mustUISearch(t, "/search/panel?offset=20&q=widget", token, true)
	if strings.Contains(next, "<html") || strings.Count(next, "data-issue-summary-row") != 3 {
		t.Fatalf("second panel should be a fragment of 3 issues: %s", next)
	}
	if !strings.Contains(next, `href="/search?q=widget"`) || strings.Contains(next, ">Next<") {
		t.Fatalf("last page should link back only: %s", next)
	}
	if !strings.Contains(next, "showing 21–23") {
		t.Fatalf("second page summary: %s", next)
	}

	// An htmx request for the page itself gets #main's content.
	frag := e.mustUISearch(t, "/search?q=widget", token, true)
	if strings.Contains(frag, "<html") || !strings.Contains(frag, "data-finder-panel") {
		t.Fatalf("htmx results page should be #main content: %s", frag)
	}

	for _, offset := range []string{"-1", "x", strconv.Itoa(store.SearchMaxIssueOffset + 1)} {
		if code, _, body := e.uiSearchGet(t, "/search?q=widget&offset="+offset, token, false); code != http.StatusBadRequest {
			t.Fatalf("offset %s code = %d body = %s", offset, code, body)
		}
	}

	missing := e.mustUISearch(t, "/search?q=zzzz-none", token, false)
	if !strings.Contains(missing, "No results for “zzzz-none”.") || !strings.Contains(missing, "data-finder-empty") {
		t.Fatalf("no-match page: %s", missing)
	}
	long := e.mustUISearch(t, "/search?q="+strings.Repeat("b", store.SearchQueryMaxRunes+1), token, false)
	if !strings.Contains(long, "data-finder-error") {
		t.Fatalf("over-long query page: %s", long)
	}
}

func TestUISearchProjectResultsPage(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, token := e.mustProjectMemberToken(t, "ui-search-project-page")
	issue := e.searchIssue(t, "Scoped thing", false)
	projectSearch := e.projectPath() + "/search"

	page := e.mustUISearch(t, projectSearch+"?q=scoped&scope=project", token, false)
	if !strings.Contains(page, `aria-label="Breadcrumb"`) || !strings.Contains(page, `aria-current="page" class="min-w-0 truncate font-medium text-slate-600 dark:text-slate-300">Search</span>`) {
		t.Fatalf("project results page should carry the project breadcrumb: %s", page)
	}
	if !strings.Contains(page, `name="scope" value="project" checked`) || !strings.Contains(page, "1 issue for “scoped”.") {
		t.Fatalf("project-only summary: %s", page)
	}
	if !strings.Contains(page, issue.Identifier) || !strings.Contains(page, `data-sidebar-view="project"`) {
		t.Fatalf("project results: %s", page)
	}

	// The project's own name matches as a project when searching everywhere.
	page = e.mustUISearch(t, projectSearch+"?q=http-test", token, false)
	if !strings.Contains(page, "data-finder-result-project") || !strings.Contains(page, "1 project for “http-test”.") {
		t.Fatalf("project hit: %s", page)
	}
}
