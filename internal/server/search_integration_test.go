package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

// searchFx is one project of the admin (private, with a private issue), a
// public project of someone else, a help desk and a private project, plus the
// people who search them.
type searchFx struct {
	e *httpEnv

	member, readonly, stranger, other model.User
	memberTok, readonlyTok            string
	strangerTok, otherTok             string

	pubKey, helpKey, privKey string
}

func (fx *searchFx) token(t *testing.T, u model.User) string {
	t.Helper()
	created, err := fx.e.store.CreateAuthToken(fx.e.ctx, store.CreateAuthTokenParams{UserID: u.ID, Kind: model.AuthTokenKindAPI, Name: "search"})
	if err != nil {
		t.Fatalf("CreateAuthToken: %v", err)
	}
	return created.RawToken
}

func (fx *searchFx) user(t *testing.T, name string) (model.User, string) {
	t.Helper()
	u, err := fx.e.store.CreateUserProfile(fx.e.ctx, name, name+"@example.com", name)
	if err != nil {
		t.Fatalf("CreateUserProfile %s: %v", name, err)
	}
	return u, fx.token(t, u)
}

func (fx *searchFx) issue(t *testing.T, ownerID, projectID uuid.UUID, title string, private bool, reporter *uuid.UUID) {
	t.Helper()
	if _, err := fx.e.store.CreateIssue(store.WithActor(fx.e.ctx, ownerID), store.CreateIssueParams{
		ProjectID: projectID, Title: title, Private: private, ReporterID: reporter,
	}); err != nil {
		t.Fatalf("CreateIssue %q: %v", title, err)
	}
}

func newSearchFx(t *testing.T) *searchFx {
	t.Helper()
	e := newMCPHTTPEnv(t, nil)
	fx := &searchFx{e: e, pubKey: "PUBQ", helpKey: "HELP", privKey: "PRIVR"}
	fx.member, fx.memberTok = fx.user(t, "srmember")
	fx.readonly, fx.readonlyTok = fx.user(t, "srreadonly")
	fx.stranger, fx.strangerTok = fx.user(t, "srstranger")
	fx.other, fx.otherTok = fx.user(t, "srother")
	if _, err := e.store.GrantProjectAccess(e.ctx, e.projectID, fx.member.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetProjectMemberRole(e.ctx, e.projectID, fx.readonly.ID, model.ProjectMemberRoleReadonly); err != nil {
		t.Fatal(err)
	}
	fx.issue(t, e.adminID, e.projectID, "alpha shared", false, nil)
	fx.issue(t, e.adminID, e.projectID, "alpha private", true, nil)
	fx.issue(t, e.adminID, e.projectID, "beta other", false, nil)

	pub, err := e.store.CreateProjectForUser(e.ctx, fx.other.ID, fx.pubKey, "Public Q", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, pub.ID, model.ProjectAccessPublic); err != nil {
		t.Fatal(err)
	}
	fx.issue(t, fx.other.ID, pub.ID, "alpha public", false, nil)
	fx.issue(t, fx.other.ID, pub.ID, "alpha hidden", true, nil)

	help, err := e.store.CreateProjectForUser(e.ctx, e.adminID, fx.helpKey, "Help desk", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.UpdateProjectAccessMode(e.ctx, help.ID, model.ProjectAccessHelpDesk); err != nil {
		t.Fatal(err)
	}
	fx.issue(t, e.adminID, help.ID, "alpha helpdesk", false, &fx.stranger.ID)

	priv, err := e.store.CreateProjectForUser(e.ctx, e.adminID, fx.privKey, "Private R", "")
	if err != nil {
		t.Fatal(err)
	}
	fx.issue(t, e.adminID, priv.ID, "alpha secret project", false, nil)
	return fx
}

type searchBody map[string]any

func (b searchBody) titles() []string {
	out := []string{}
	for _, raw := range b["issues"].([]any) {
		out = append(out, raw.(map[string]any)["title"].(string))
	}
	return out
}

func (b searchBody) sortedTitles() []string {
	out := b.titles()
	sort.Strings(out)
	return out
}

func (b searchBody) projectKeys() []string {
	out := []string{}
	for _, raw := range b["projects"].([]any) {
		p := raw.(map[string]any)
		out = append(out, p["owner"].(string)+"/"+p["key"].(string))
	}
	return out
}

func (fx *searchFx) rest(t *testing.T, token, path string) searchBody {
	t.Helper()
	code, body := fx.e.doWithToken(t, token, http.MethodGet, path, nil)
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, code, body)
	}
	var out searchBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return out
}

func (fx *searchFx) mcp(t *testing.T, token string, args map[string]any) searchBody {
	t.Helper()
	session := mcpConnect(t, fx.e, token)
	raw := mcpCall(t, fx.e, session, "track_search", args)
	out := searchBody{}
	for k, v := range raw {
		var decoded any
		if err := json.Unmarshal(v, &decoded); err != nil {
			t.Fatal(err)
		}
		out[k] = decoded
	}
	return out
}

func sameSearch(t *testing.T, what string, a, b searchBody) {
	t.Helper()
	if !reflect.DeepEqual(a, b) {
		aj, _ := json.Marshal(a)
		bj, _ := json.Marshal(b)
		t.Fatalf("%s: REST and MCP differ\nREST: %s\nMCP:  %s", what, aj, bj)
	}
}

func searchQuery(q string, extra ...string) string {
	v := url.Values{"q": {q}}
	for i := 0; i+1 < len(extra); i += 2 {
		v.Set(extra[i], extra[i+1])
	}
	return v.Encode()
}

func TestSearchRESTAndMCPAgree(t *testing.T) {
	t.Parallel()
	fx := newSearchFx(t)
	e := fx.e
	admin := e.ownerUsername
	pubRef := fx.other.Username + "/" + fx.pubKey

	cases := []struct {
		name    string
		token   string
		project string // owner/KEY or ""
		only    bool
		want    []string
	}{
		{"owner sees private issues and their projects", e.authToken, "", false,
			[]string{"alpha helpdesk", "alpha private", "alpha secret project", "alpha shared"}},
		{"member sees private issues", fx.memberTok, "", false, []string{"alpha private", "alpha shared"}},
		{"read-only member sees private issues", fx.readonlyTok, "", false, []string{"alpha private", "alpha shared"}},
		{"stranger finds nothing alone, even of a public project and a help desk they reported on", fx.strangerTok, "", false, []string{}},
		{"stranger with a public project by link sees its public issues", fx.strangerTok, pubRef, false, []string{"alpha public"}},
		{"stranger searching only that project", fx.strangerTok, pubRef, true, []string{"alpha public"}},
		{"member adds a public project", fx.memberTok, pubRef, false, []string{"alpha private", "alpha public", "alpha shared"}},
		{"owner of the public project sees its private issue", fx.otherTok, pubRef, false, []string{"alpha hidden", "alpha public"}},
		{"member searching only their project", fx.memberTok, admin + "/" + e.projKey, true, []string{"alpha private", "alpha shared"}},
		{"stranger searching only a project they cannot read is forbidden", fx.strangerTok, admin + "/" + e.projKey, true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restPath := "/search?" + searchQuery("alpha")
			args := map[string]any{"query": "alpha"}
			if tc.project != "" {
				restPath = "/search?" + searchQuery("alpha", "project", tc.project)
				owner, key, _ := strings.Cut(tc.project, "/")
				args["owner"], args["key"] = owner, key
			}
			if tc.only {
				args["only_project"] = true
				restPath = "/" + strings.Replace(tc.project, "/", "/projects/", 1) + "/search?" + searchQuery("alpha")
			}
			if tc.want == nil {
				if code, _ := e.doWithToken(t, tc.token, http.MethodGet, restPath, nil); code != http.StatusForbidden {
					t.Fatalf("REST code = %d, want 403", code)
				}
				session := mcpConnect(t, e, tc.token)
				requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_search", args), "forbidden")
				return
			}
			rest := fx.rest(t, tc.token, restPath)
			if got := rest.sortedTitles(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("titles = %q, want %q", got, tc.want)
			}
			sameSearch(t, tc.name, rest, fx.mcp(t, tc.token, args))
		})
	}
}

func TestSearchShapePagingAndProjectHits(t *testing.T) {
	t.Parallel()
	fx := newSearchFx(t)
	e := fx.e
	for _, title := range []string{"page one", "page two", "page three"} {
		fx.issue(t, e.adminID, e.projectID, title, false, nil)
	}
	first := fx.rest(t, fx.memberTok, "/search?"+searchQuery("page", "limit", "2"))
	if len(first.titles()) != 2 || first["next_offset"] != float64(2) || first["issue_count"] != float64(3) || first["issue_count_capped"] != false || first["query"] != "page" {
		t.Fatalf("page 1 = %v", first)
	}
	second := fx.rest(t, fx.memberTok, "/search?"+searchQuery("page", "limit", "2", "offset", "2"))
	if len(second.titles()) != 1 || second["next_offset"] != nil {
		t.Fatalf("page 2 = %v", second)
	}
	sameSearch(t, "page 1", first, fx.mcp(t, fx.memberTok, map[string]any{"query": "page", "limit": 2}))
	sameSearch(t, "page 2", second, fx.mcp(t, fx.memberTok, map[string]any{"query": "page", "limit": 2, "offset": 2}))

	issue := first["issues"].([]any)[0].(map[string]any)
	project := issue["project"].(map[string]any)
	if issue["match"] != "title" || project["owner"] != e.ownerUsername || project["key"] != e.projKey || project["name"] != "mcp-test" || issue["identifier"] == nil || issue["status"] == nil {
		t.Fatalf("issue = %v", issue)
	}

	// A project hit by key, and the key of an issue.
	hits := fx.rest(t, fx.memberTok, "/search?"+searchQuery(strings.ToLower(e.projKey)))
	if got := hits.projectKeys(); !reflect.DeepEqual(got, []string{e.ownerUsername + "/" + e.projKey}) {
		t.Fatalf("project hits = %v", got)
	}
	ph := hits["projects"].([]any)[0].(map[string]any)
	if ph["match"] != "key" || ph["name"] != "mcp-test" {
		t.Fatalf("project hit = %v", ph)
	}
	sameSearch(t, "project hit", hits, fx.mcp(t, fx.memberTok, map[string]any{"query": strings.ToLower(e.projKey)}))
	byKey := fx.rest(t, fx.memberTok, "/search?"+searchQuery(e.projKey+"-3"))
	if got := byKey.titles(); !reflect.DeepEqual(got, []string{"beta other"}) || byKey["issues"].([]any)[0].(map[string]any)["match"] != "key" {
		t.Fatalf("by key = %v", byKey)
	}
	// The project route never lists projects.
	scoped := fx.rest(t, fx.memberTok, "/"+e.ownerUsername+"/projects/"+e.projKey+"/search?"+searchQuery(strings.ToLower(e.projKey)))
	if len(scoped.projectKeys()) != 0 {
		t.Fatalf("scoped projects = %v", scoped.projectKeys())
	}
}

func TestSearchLeavesOutWhatTheCallerCannotRead(t *testing.T) {
	t.Parallel()
	fx := newSearchFx(t)
	e := fx.e
	pubRef := fx.other.Username + "/" + fx.pubKey

	// A removed member loses the project at once.
	before := fx.rest(t, fx.memberTok, "/search?"+searchQuery("alpha"))
	if len(before.titles()) != 2 {
		t.Fatalf("before = %v", before.titles())
	}
	if err := e.store.RevokeProjectAccess(e.ctx, e.projectID, fx.member.ID); err != nil {
		t.Fatal(err)
	}
	after := fx.rest(t, fx.memberTok, "/search?"+searchQuery("alpha"))
	sameSearch(t, "removed member", after, fx.mcp(t, fx.memberTok, map[string]any{"query": "alpha"}))
	if len(after.titles()) != 0 {
		t.Fatalf("removed member sees %v", after.titles())
	}

	// A help desk is not searchable by a reporter who isn't a member: no
	// project-level read, so the project param is refused like any other route.
	helpRef := e.ownerUsername + "/" + fx.helpKey
	if code, _ := e.doWithToken(t, fx.strangerTok, http.MethodGet, "/search?"+searchQuery("alpha", "project", helpRef), nil); code != http.StatusForbidden {
		t.Fatalf("help desk by param = %d, want 403", code)
	}
	if code, _ := e.doWithToken(t, fx.strangerTok, http.MethodGet, "/"+e.ownerUsername+"/projects/"+fx.helpKey+"/search?"+searchQuery("alpha"), nil); code != http.StatusForbidden {
		t.Fatalf("help desk route = %d, want 403", code)
	}
	session := mcpConnect(t, e, fx.strangerTok)
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_search", map[string]any{"query": "alpha", "owner": e.ownerUsername, "key": fx.helpKey}), "forbidden")

	// A private project is refused to a non-member, signed out it is a 401.
	privRef := e.ownerUsername + "/" + fx.privKey
	if code, _ := e.doWithToken(t, fx.strangerTok, http.MethodGet, "/search?"+searchQuery("alpha", "project", privRef), nil); code != http.StatusForbidden {
		t.Fatalf("private project = %d, want 403", code)
	}
	if code, _ := e.doUnauth(t, http.MethodGet, "/search?"+searchQuery("alpha", "project", privRef), nil); code != http.StatusUnauthorized {
		t.Fatalf("signed-out private project = %d, want 401", code)
	}

	// A project that does not exist is missing.
	if code, _ := e.doWithToken(t, fx.strangerTok, http.MethodGet, "/search?"+searchQuery("alpha", "project", "nobody/NOPE"), nil); code != http.StatusNotFound {
		t.Fatalf("missing project = %d, want 404", code)
	}
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_search", map[string]any{"query": "alpha", "owner": "nobody", "key": "NOPE"}), "not_found")

	// Signed out: the public project's route and param show public issues
	// alone, the same as a stranger's; with no project there is nothing.
	pubPath := "/" + fx.other.Username + "/projects/" + fx.pubKey + "/search?" + searchQuery("alpha")
	signedOut := fx.rest(t, "", pubPath)
	if got := signedOut.titles(); !reflect.DeepEqual(got, []string{"alpha public"}) {
		t.Fatalf("signed-out route = %v", got)
	}
	sameSearch(t, "signed out vs stranger", signedOut, fx.mcp(t, fx.strangerTok, map[string]any{"query": "alpha", "owner": fx.other.Username, "key": fx.pubKey, "only_project": true}))
	sameSearch(t, "signed-out param", fx.rest(t, "", "/search?"+searchQuery("alpha", "project", pubRef)), fx.rest(t, fx.strangerTok, "/search?"+searchQuery("alpha", "project", pubRef)))
	nothing := fx.rest(t, "", "/search?"+searchQuery("alpha"))
	if len(nothing.titles()) != 0 || len(nothing.projectKeys()) != 0 || nothing["issue_count"] != float64(0) {
		t.Fatalf("signed-out search = %v", nothing)
	}
	// A dead credential is refused, not read as signed out.
	if code, _ := e.doWithToken(t, "not-a-token", http.MethodGet, "/search?"+searchQuery("alpha", "project", pubRef), nil); code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", code)
	}
	// A signed-out visitor is sent to sign in for a project route they can't read.
	if code, _ := e.doUnauth(t, http.MethodGet, "/"+e.ownerUsername+"/projects/"+e.projKey+"/search?"+searchQuery("alpha"), nil); code != http.StatusUnauthorized {
		t.Fatalf("signed-out private route = %d, want 401", code)
	}
	// And a project the signed-out visitor can't see, or names badly, is also 401 on the param.
	for _, project := range []string{"nobody/NOPE", "no-slash", "bad owner!/KEY", pubRef + "x1"} {
		if code, _ := e.doUnauth(t, http.MethodGet, "/search?"+searchQuery("alpha", "project", project), nil); code != http.StatusUnauthorized {
			t.Fatalf("signed-out project %q = %d, want 401", project, code)
		}
	}
}

func TestSearchValidation(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	long := strings.Repeat("x", 101)
	for _, query := range []string{
		"/search",
		"/search?q=",
		"/search?q=%20%20",
		"/search?q=" + long,
		"/search?q=a&limit=abc",
		"/search?q=a&limit=-1",
		"/search?q=a&limit=51",
		"/search?q=a&offset=abc",
		"/search?q=a&offset=-1",
		"/search?q=a&offset=501",
		"/search?q=a&project=no-slash",
		"/search?q=a&project=bad%20owner/KEY",
		"/search?q=a&project=" + e.ownerUsername + "/1bad",
		"/" + e.ownerUsername + "/projects/" + e.projKey + "/search",
		"/" + e.ownerUsername + "/projects/" + e.projKey + "/search?q=a&limit=0x",
		"/bad%20owner/projects/" + e.projKey + "/search?q=a",
		"/" + e.ownerUsername + "/projects/1bad/search?q=a",
	} {
		if code, body := e.do(t, http.MethodGet, query, nil); code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d %s, want 400", query, code, body)
		}
	}
	// limit=0 and a missing limit both mean the default.
	if code, body := e.do(t, http.MethodGet, "/search?q=a&limit=0", nil); code != http.StatusOK {
		t.Fatalf("limit=0 = %d %s", code, body)
	}
	// Signed out, a bad query is rejected as 400 before any project is read.
	if code, _ := e.doUnauth(t, http.MethodGet, "/search?q=", nil); code != http.StatusBadRequest {
		t.Fatalf("signed-out empty q = %d, want 400", code)
	}

	session := mcpConnect(t, e, e.authToken)
	for name, args := range map[string]map[string]any{
		"empty query":       {"query": ""},
		"blank query":       {"query": "   "},
		"long query":        {"query": long},
		"limit too big":     {"query": "a", "limit": 51},
		"negative limit":    {"query": "a", "limit": -1},
		"offset too big":    {"query": "a", "offset": 501},
		"negative offset":   {"query": "a", "offset": -1},
		"owner without key": {"query": "a", "owner": e.ownerUsername},
		"key without owner": {"query": "a", "key": e.projKey},
		"bad owner":         {"query": "a", "owner": "bad owner!", "key": e.projKey},
		"bad key":           {"query": "a", "owner": e.ownerUsername, "key": "1bad"},
		"only without ref":  {"query": "a", "only_project": true},
	} {
		t.Run(name, func(t *testing.T) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_search", args), "validation_error")
		})
	}
	// Maximum bounds are allowed.
	mcpCall(t, e, session, "track_search", map[string]any{"query": long[:100], "limit": 50, "offset": 500})
	if code, body := e.do(t, http.MethodGet, "/search?q=a&limit=50&offset=500", nil); code != http.StatusOK {
		t.Fatalf("max bounds = %d %s", code, body)
	}
}

func TestSearchToolIsReadOnly(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	tools, err := session.ListTools(e.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "track_search" {
			if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				t.Fatalf("track_search annotations = %+v", tool.Annotations)
			}
			return
		}
	}
	t.Fatal("track_search is not listed")
}
