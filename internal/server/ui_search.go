package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

const (
	// uiSearchPaletteIssueLimit and uiSearchPaletteProjectLimit keep the
	// palette to one screen; "See all" opens the results page for the rest.
	uiSearchPaletteIssueLimit   = 8
	uiSearchPaletteProjectLimit = 4
	uiSearchPaletteRecentLimit  = 5
	// uiSearchPageIssueLimit is one page of the results page.
	uiSearchPageIssueLimit = 20
)

const (
	uiSearchScopeAll     = "all"
	uiSearchScopeProject = "project"
)

// uiSearchTriggerData is the search link beside the page title and in the
// phone app bar. Action is the results page the link opens without script.
type uiSearchTriggerData struct {
	Action    string
	Label     string
	Available bool
}

type uiSearchProjectOption struct {
	Project model.Project
}

type uiSearchIssueOption struct {
	Issue model.Issue
	// ProjectName is set when results span projects, so a title that recurs
	// across projects still says which one it belongs to.
	ProjectName string
}

// uiSearchPaletteData is one answer to the palette: results for a query, or
// recent issues and a hint before anything is typed.
type uiSearchPaletteData struct {
	Query           string
	Error           string
	Projects        []uiSearchProjectOption
	Issues          []uiSearchIssueOption
	Recent          []uiSearchIssueOption
	IssueCountLabel string
	OptionCount     int
	StatusText      string
	AllHref         string
	AllPanel        string
	Hint            string
}

type uiSearchScopeOption struct {
	Value  string
	Label  string
	Active bool
}

// uiSearchPanelData is the results page, /search or a project's /search. It
// is a plain GET form, so every state has a URL that works without script.
type uiSearchPanelData struct {
	Project         *model.Project
	Breadcrumb      uiBreadcrumbData
	Action          string
	Description     string
	Query           string
	Error           string
	Hint            string
	Summary         string
	ScopeOptions    []uiSearchScopeOption
	Projects        []uiSearchProjectOption
	Issues          []uiIssueItem
	IssueCountLabel string
	PrevHref        string
	PrevPanel       string
	NextHref        string
	NextPanel       string
}

// uiSearchContext is what one UI search request asks for, read from its
// route and query string.
type uiSearchContext struct {
	User    model.User
	Project *model.Project
	// Action is the results page for this context: /search, or the project's
	// own search page.
	Action string
	Scope  string
	Query  string
	Offset int
}

func (c uiSearchContext) signedIn() bool {
	return c.User.ID != uuid.Nil
}

// projectOnly is a search of the page's project alone: asked for, or the only
// project a signed-out visitor may search.
func (c uiSearchContext) projectOnly() bool {
	return c.Project != nil && (c.Scope == uiSearchScopeProject || !c.signedIn())
}

func (c uiSearchContext) values(offset int) url.Values {
	values := url.Values{}
	values.Set("q", c.Query)
	if c.Project != nil && c.signedIn() {
		values.Set("scope", c.Scope)
	}
	if offset > 0 {
		values.Set("offset", strconv.Itoa(offset))
	}
	return values
}

func (c uiSearchContext) href(offset int) string {
	return c.Action + "?" + c.values(offset).Encode()
}

func (c uiSearchContext) panelHref(offset int) string {
	return c.Action + "/panel?" + c.values(offset).Encode()
}

func uiProjectSearchPath(project model.Project) string {
	return uiProjectPath(project) + "/search"
}

// uiSearchTrigger is the search link for a page about project, or for any
// other page when project is nil. A signed-out visitor can search only a
// project they are reading.
func uiSearchTrigger(project *model.Project, signedIn bool) *uiSearchTriggerData {
	trigger := &uiSearchTriggerData{Action: "/search", Label: "Search", Available: signedIn}
	if project != nil {
		trigger.Action = uiProjectSearchPath(*project)
		trigger.Available = true
		if !signedIn {
			trigger.Label = "Search " + project.Key
		}
	}
	return trigger
}

// uiShellSearchProject is the project a page is about, for its search link.
// It matches the pages that mark their root with data-finder-scope, which is
// where app.js reads the project after an htmx navigation.
func uiShellSearchProject(data uiShellData) *model.Project {
	switch {
	case data.ErrorPanel != nil:
		return nil
	case data.SearchPanel != nil:
		return data.SearchPanel.Project
	case data.ProjectPanel != nil:
		return &data.ProjectPanel.Project
	case data.IssuePanel != nil:
		return &data.IssuePanel.Project
	case data.ContextManager != nil:
		return &data.ContextManager.Project
	case data.TagManager != nil:
		return &data.TagManager.Project
	case data.DeletedPanel != nil:
		return &data.DeletedPanel.Project
	case data.DeletedIssuePanel != nil:
		return &data.DeletedIssuePanel.Project
	}
	return nil
}

func uiSearchScope(raw string) string {
	if raw == uiSearchScopeProject {
		return uiSearchScopeProject
	}
	return uiSearchScopeAll
}

// uiSearchContextFromRequest reads q, scope and offset. On a project's search
// route it also checks the viewer may read the project, the same check every
// project page makes, before anything is searched.
func (s *Server) uiSearchContextFromRequest(w http.ResponseWriter, r *http.Request, projectRoute bool) (uiSearchContext, bool) {
	query := r.URL.Query()
	c := uiSearchContext{
		User:   currentUser(r),
		Action: "/search",
		Scope:  uiSearchScope(query.Get("scope")),
		Query:  query.Get("q"),
	}
	if raw := query.Get("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > store.SearchMaxIssueOffset {
			http.Error(w, "invalid offset", http.StatusBadRequest)
			return uiSearchContext{}, false
		}
		c.Offset = offset
	}
	if !projectRoute {
		return c, true
	}
	project, ok := s.uiProjectFromRoute(w, r)
	if !ok {
		return uiSearchContext{}, false
	}
	permissions, err := s.uiProjectPermissions(r.Context(), c.User, project.ID)
	if err != nil {
		// Defensive: the project was just read by its route.
		writeUIStoreError(w, err)
		return uiSearchContext{}, false
	}
	if !permissions.CanRead {
		writeUIStoreError(w, errUIForbidden)
		return uiSearchContext{}, false
	}
	c.Project = &project
	c.Action = uiProjectSearchPath(project)
	return c, true
}

// uiRunSearch runs the shared search for one UI request. An empty query
// searches nothing; a query the search refuses comes back as a message.
func (s *Server) uiRunSearch(ctx context.Context, c uiSearchContext, limit, offset int) (store.SearchResults, string, string, error) {
	if strings.TrimSpace(c.Query) == "" {
		return store.SearchResults{}, "", "", nil
	}
	req := searchRequest{Query: c.Query, Limit: limit, Offset: offset, OnlyProject: c.projectOnly()}
	if c.signedIn() {
		user := c.User
		req.User = &user
	}
	if c.Project != nil {
		req.Project = &searchProjectRef{Owner: c.Project.OwnerUsername, Key: c.Project.Key}
	}
	query, results, err := s.searchResults(ctx, req)
	if errors.Is(err, store.ErrInvalidSearch) {
		// The UI bounds its own limit and offset, so only the query's length
		// is left to refuse.
		return store.SearchResults{}, strings.TrimSpace(c.Query), uiSearchTooLong, nil
	}
	return results, query, "", err
}

var uiSearchTooLong = fmt.Sprintf("Search for %d characters or fewer.", store.SearchQueryMaxRunes)

func uiSearchCountLabel(results store.SearchResults) string {
	if results.IssueCountCapped {
		return fmt.Sprintf("%d+", results.IssueCount)
	}
	return strconv.Itoa(results.IssueCount)
}

func uiSearchPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func uiSearchHint(c uiSearchContext) string {
	if c.Project != nil {
		return fmt.Sprintf("Type an issue key such as %s-12, or words from a title.", c.Project.Key)
	}
	return "Type an issue key, a project name or words from an issue title."
}

func uiSearchProjectOptions(hits []store.SearchProjectHit) []uiSearchProjectOption {
	options := make([]uiSearchProjectOption, 0, len(hits))
	for _, hit := range hits {
		options = append(options, uiSearchProjectOption{Project: hit.Project})
	}
	return options
}

func uiSearchIssueOptions(hits []store.SearchIssueHit, projectOnly bool) []uiSearchIssueOption {
	options := make([]uiSearchIssueOption, 0, len(hits))
	for _, hit := range hits {
		option := uiSearchIssueOption{Issue: hit.Issue}
		if !projectOnly {
			option.ProjectName = hit.ProjectName
		}
		options = append(options, option)
	}
	return options
}

func (s *Server) uiSearchPalette(w http.ResponseWriter, r *http.Request, projectRoute bool) {
	c, ok := s.uiSearchContextFromRequest(w, r, projectRoute)
	if !ok {
		return
	}
	data, err := s.uiBuildSearchPalette(r.Context(), c)
	if err != nil {
		writeUIStoreError(w, err)
		return
	}
	// The answer depends on who asks and changes as issues do.
	w.Header().Set("Cache-Control", "no-store")
	renderUITemplate(w, http.StatusOK, "search-palette-results", data)
}

func (s *Server) uiBuildSearchPalette(ctx context.Context, c uiSearchContext) (uiSearchPaletteData, error) {
	data := uiSearchPaletteData{Hint: uiSearchHint(c)}
	results, query, message, err := s.uiRunSearch(ctx, c, uiSearchPaletteIssueLimit, 0)
	if err != nil {
		return uiSearchPaletteData{}, err
	}
	data.Query = query
	c.Query = query
	if message != "" {
		data.Error = message
		data.StatusText = message
		return data, nil
	}
	if query == "" {
		if c.signedIn() {
			recents, err := s.uiRecentIssues(ctx, c.User)
			if err != nil {
				return uiSearchPaletteData{}, err
			}
			for _, issue := range recents {
				if len(data.Recent) == uiSearchPaletteRecentLimit {
					break
				}
				data.Recent = append(data.Recent, uiSearchIssueOption{Issue: issue})
			}
		}
		data.OptionCount = len(data.Recent)
		if data.OptionCount > 0 {
			data.StatusText = uiSearchPlural(data.OptionCount, "recent issue", "recent issues")
		}
		return data, nil
	}
	projects := results.Projects
	if len(projects) > uiSearchPaletteProjectLimit {
		projects = projects[:uiSearchPaletteProjectLimit]
	}
	data.Projects = uiSearchProjectOptions(projects)
	data.Issues = uiSearchIssueOptions(results.Issues, c.projectOnly())
	data.IssueCountLabel = uiSearchCountLabel(results)
	data.AllHref = c.href(0)
	data.AllPanel = c.panelHref(0)
	data.OptionCount = len(data.Projects) + len(data.Issues)
	if data.OptionCount == 0 {
		data.StatusText = "No results"
	} else {
		// The "See all" row is an option too.
		data.OptionCount++
		data.StatusText = uiSearchResultSummary(len(results.Projects), results)
	}
	return data, nil
}

func uiSearchResultSummary(projects int, results store.SearchResults) string {
	issues := uiSearchPlural(results.IssueCount, "issue", "issues")
	if results.IssueCountCapped {
		issues = fmt.Sprintf("More than %d issues", results.IssueCount)
	}
	switch {
	case projects == 0:
		return issues
	case results.IssueCount == 0:
		return uiSearchPlural(projects, "project", "projects")
	}
	return uiSearchPlural(projects, "project", "projects") + " and " + issues
}

func (s *Server) uiSearchPage(w http.ResponseWriter, r *http.Request, projectRoute bool) {
	c, ok := s.uiSearchContextFromRequest(w, r, projectRoute)
	if !ok {
		return
	}
	panel, err := s.uiBuildSearchPanel(r.Context(), c)
	if err != nil {
		writeUIStoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	active := uiSidebarState{View: "search"}
	if c.Project != nil {
		active = uiSidebarState{View: "project", ProjectID: c.Project.ID}
	}
	s.renderUIShell(w, r, http.StatusOK, uiShellData{
		User:          c.User,
		SidebarActive: active,
		SearchPanel:   &panel,
	})
}

func (s *Server) uiSearchPanel(w http.ResponseWriter, r *http.Request, projectRoute bool) {
	c, ok := s.uiSearchContextFromRequest(w, r, projectRoute)
	if !ok {
		return
	}
	panel, err := s.uiBuildSearchPanel(r.Context(), c)
	if err != nil {
		writeUIStoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	renderUITemplate(w, http.StatusOK, "search-panel", panel)
}

func (s *Server) uiBuildSearchPanel(ctx context.Context, c uiSearchContext) (uiSearchPanelData, error) {
	panel := uiSearchPanelData{
		Project:     c.Project,
		Action:      c.Action,
		Description: "Find projects and issues you can read.",
		Hint:        uiSearchHint(c),
	}
	if c.Project != nil {
		panel.Breadcrumb = uiBreadcrumbData{Items: append(uiProjectBreadcrumbItems(*c.Project), uiBreadcrumbItem{Label: "Search", Current: true})}
		if c.signedIn() {
			panel.Description = fmt.Sprintf("Search %s, or every project you can read with %s first.", c.Project.Key, c.Project.Key)
			panel.ScopeOptions = []uiSearchScopeOption{
				{Value: uiSearchScopeAll, Label: "All projects", Active: c.Scope == uiSearchScopeAll},
				{Value: uiSearchScopeProject, Label: c.Project.Key, Active: c.Scope == uiSearchScopeProject},
			}
		} else {
			panel.Description = "Search the issues in " + c.Project.Name + "."
		}
	}
	results, query, message, err := s.uiRunSearch(ctx, c, uiSearchPageIssueLimit, c.Offset)
	if err != nil {
		return uiSearchPanelData{}, err
	}
	panel.Query = query
	c.Query = query
	if message != "" {
		panel.Error = message
		return panel, nil
	}
	if query == "" {
		return panel, nil
	}
	// Projects lead the first page only; later pages carry on through issues.
	if c.Offset == 0 {
		panel.Projects = uiSearchProjectOptions(results.Projects)
	}
	for _, hit := range results.Issues {
		panel.Issues = append(panel.Issues, uiIssueItem{Issue: hit.Issue})
	}
	panel.IssueCountLabel = uiSearchCountLabel(results)
	panel.Summary = uiSearchPanelSummary(c, len(panel.Projects), results, len(panel.Issues))
	if c.Offset > 0 {
		prev := c.Offset - uiSearchPageIssueLimit
		if prev < 0 {
			prev = 0
		}
		panel.PrevHref = c.href(prev)
		panel.PrevPanel = c.panelHref(prev)
	}
	if results.HasMoreIssues && c.Offset+len(results.Issues) <= store.SearchMaxIssueOffset {
		next := c.Offset + len(results.Issues)
		panel.NextHref = c.href(next)
		panel.NextPanel = c.panelHref(next)
	}
	return panel, nil
}

func uiSearchPanelSummary(c uiSearchContext, projects int, results store.SearchResults, shown int) string {
	if results.IssueCount == 0 && projects == 0 {
		return fmt.Sprintf("No results for “%s”.", c.Query)
	}
	summary := fmt.Sprintf("%s for “%s”", uiSearchResultSummary(projects, results), c.Query)
	if shown > 0 && (c.Offset > 0 || results.HasMoreIssues) {
		summary += fmt.Sprintf(" · showing %d–%d", c.Offset+1, c.Offset+shown)
	}
	return summary + "."
}
