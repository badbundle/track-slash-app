package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

// searchProjectHitLimit is how many project hits a search across projects
// returns beside its issues.
const searchProjectHitLimit = 5

// errSearchForbidden is a search scoped to a project the caller can't read.
// Each surface maps it as it does for any other project route.
var errSearchForbidden = errors.New("forbidden")

// searchProjectRef names the one project a search may be scoped to.
type searchProjectRef struct {
	Owner string
	Key   string
}

// searchRequest is what REST, MCP and the web UI hand to runSearch, already
// parsed: they differ only in how they read and answer a request.
type searchRequest struct {
	// User is the signed-in caller; nil is a signed-out visitor.
	User   *model.User
	Query  string
	Limit  int
	Offset int
	// Project scopes the search to one project the caller may read, or adds
	// it to their own projects when OnlyProject is false.
	Project     *searchProjectRef
	OnlyProject bool
}

type searchProjectJSON struct {
	Owner string `json:"owner"`
	Key   string `json:"key"`
	Name  string `json:"name"`
	Match string `json:"match"`
}

type searchIssueProjectJSON struct {
	Owner string `json:"owner"`
	Key   string `json:"key"`
	Name  string `json:"name"`
}

type searchIssueJSON struct {
	model.Issue
	Project searchIssueProjectJSON `json:"project"`
	Match   string                 `json:"match"`
}

type searchResponse struct {
	Query            string              `json:"query"`
	Projects         []searchProjectJSON `json:"projects"`
	Issues           []searchIssueJSON   `json:"issues"`
	IssueCount       int                 `json:"issue_count"`
	IssueCountCapped bool                `json:"issue_count_capped"`
	NextOffset       *int                `json:"next_offset"`
}

// mcpOutput is the same payload as the REST body.
func (r searchResponse) mcpOutput() mcpToolOutput {
	return mcpToolOutput{
		"query":              r.Query,
		"projects":           r.Projects,
		"issues":             r.Issues,
		"issue_count":        r.IssueCount,
		"issue_count_capped": r.IssueCountCapped,
		"next_offset":        r.NextOffset,
	}
}

// runSearch is the one search every surface calls. A project the caller
// can't read is refused with the project-level check the project routes use,
// and the store filters what the caller may see before it ranks anything.
// searchResults runs a search for a caller and returns the normalized query
// with the store's hits. REST, MCP and the web search all go through it, so
// one viewer gets the same results everywhere.
func (s *Server) searchResults(ctx context.Context, req searchRequest) (string, store.SearchResults, error) {
	query, err := store.NormalizeSearchQuery(req.Query)
	if err != nil {
		return "", store.SearchResults{}, err
	}
	params := store.SearchParams{Query: query, IssueLimit: req.Limit, IssueOffset: req.Offset, OnlyExtra: req.OnlyProject}
	var user model.User
	if req.User != nil {
		user = *req.User
		params.UserID = &user.ID
	}
	if req.Project != nil {
		project, err := s.store.GetProjectByOwnerKey(ctx, req.Project.Owner, req.Project.Key)
		if err != nil {
			return "", store.SearchResults{}, err
		}
		permissions, err := s.store.ProjectPermissionsForUser(ctx, user, project.ID)
		if err != nil {
			return "", store.SearchResults{}, err // defensive: the project was just found, so only a DB outage fails here
		}
		if !permissions.CanRead {
			return "", store.SearchResults{}, errSearchForbidden
		}
		params.Extra = &store.SearchProjectScope{ID: project.ID, IncludePrivate: permissions.CanReadMembersOnly}
	}
	if !req.OnlyProject {
		params.ProjectLimit = searchProjectHitLimit
	}
	results, err := s.store.Search(ctx, params)
	return query, results, err
}

// runSearch answers REST and MCP with the JSON shape of a search.
func (s *Server) runSearch(ctx context.Context, req searchRequest) (searchResponse, error) {
	query, results, err := s.searchResults(ctx, req)
	if err != nil {
		return searchResponse{}, err
	}
	resp := searchResponse{
		Query:            query,
		Projects:         make([]searchProjectJSON, 0, len(results.Projects)),
		Issues:           make([]searchIssueJSON, 0, len(results.Issues)),
		IssueCount:       results.IssueCount,
		IssueCountCapped: results.IssueCountCapped,
	}
	for _, hit := range results.Projects {
		resp.Projects = append(resp.Projects, searchProjectJSON{
			Owner: hit.Project.OwnerUsername, Key: hit.Project.Key, Name: hit.Project.Name, Match: hit.Match,
		})
	}
	for _, hit := range results.Issues {
		resp.Issues = append(resp.Issues, searchIssueJSON{
			Issue:   hit.Issue,
			Project: searchIssueProjectJSON{Owner: hit.ProjectOwner, Key: hit.ProjectKey, Name: hit.ProjectName},
			Match:   hit.Match,
		})
	}
	resp.NextOffset = searchNextOffset(req.Offset, len(results.Issues), results.HasMoreIssues)
	return resp, nil
}

// searchNextOffset is the offset of the next page, or nil when there is none
// a caller may ask for: past store.SearchMaxIssueOffset the search refuses
// the offset, so offering it would only lead to an error.
func searchNextOffset(offset, returned int, more bool) *int {
	next := offset + returned
	if !more || returned == 0 || next > store.SearchMaxIssueOffset {
		return nil
	}
	return &next
}

// parseSearchProjectParam reads owner/KEY, the way the project param names a
// project.
func parseSearchProjectParam(raw string) (searchProjectRef, error) {
	owner, key, ok := strings.Cut(strings.TrimSpace(raw), "/")
	if !ok {
		return searchProjectRef{}, errors.New("project must look like owner/KEY")
	}
	owner, err := store.NormalizeUsername(owner)
	if err != nil {
		return searchProjectRef{}, err
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if !projectKeyRe.MatchString(key) {
		return searchProjectRef{}, errors.New("invalid project key")
	}
	return searchProjectRef{Owner: owner, Key: key}, nil
}

func parseSearchInt(raw, name string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errors.New(name + " must be a number")
	}
	return n, nil
}

// searchRequestFromHTTP reads q, limit and offset, and the signed-in caller.
func searchRequestFromHTTP(w http.ResponseWriter, r *http.Request) (searchRequest, bool) {
	query := r.URL.Query()
	limit, err := parseSearchInt(query.Get("limit"), "limit")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return searchRequest{}, false
	}
	offset, err := parseSearchInt(query.Get("offset"), "offset")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return searchRequest{}, false
	}
	req := searchRequest{Query: query.Get("q"), Limit: limit, Offset: offset}
	if user := currentUser(r); user.ID != uuid.Nil {
		req.User = &user
	}
	return req, true
}

func writeSearchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidSearch):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errSearchForbidden):
		writeForbidden(w)
	default:
		writeStoreError(w, err)
	}
}

// search is GET /api/v1/search: the caller's own projects, plus the project
// named by ?project=owner/KEY. A signed-out request gets that project alone.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	req, ok := searchRequestFromHTTP(w, r)
	if !ok {
		return
	}
	if raw := r.URL.Query().Get("project"); raw != "" {
		ref, err := parseSearchProjectParam(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.Project = &ref
	}
	s.finishSearch(w, r, req)
}

// searchProject is GET /api/v1/{owner}/projects/{key}/search: that project
// alone, readable signed out when the project is public.
func (s *Server) searchProject(w http.ResponseWriter, r *http.Request) {
	req, ok := searchRequestFromHTTP(w, r)
	if !ok {
		return
	}
	owner, ok := normalizeOwnerParam(w, r)
	if !ok {
		return
	}
	key, ok := normalizeProjectKeyParam(w, r)
	if !ok {
		return
	}
	req.Project = &searchProjectRef{Owner: owner, Key: key}
	req.OnlyProject = true
	s.finishSearch(w, r, req)
}

func (s *Server) finishSearch(w http.ResponseWriter, r *http.Request, req searchRequest) {
	resp, err := s.runSearch(r.Context(), req)
	if err != nil {
		writeSearchError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// searchAnonymousAllowed lets a request with no credential reach the search
// route: with no project it finds nothing, and with one it needs a project a
// signed-out visitor can read, as on the project routes.
func (s *Server) searchAnonymousAllowed(r *http.Request) bool {
	raw := r.URL.Query().Get("project")
	if raw == "" {
		return true
	}
	ref, err := parseSearchProjectParam(raw)
	if err != nil {
		return false
	}
	project, err := s.store.GetProjectByOwnerKey(r.Context(), ref.Owner, ref.Key)
	if err != nil {
		return false
	}
	permissions, err := s.store.ProjectPermissionsForUser(r.Context(), model.User{}, project.ID)
	return err == nil && permissions.CanRead
}
