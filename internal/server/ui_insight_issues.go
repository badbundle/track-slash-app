package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

const (
	// uiInsightIssuesPageSize is one page of a chart drill-down.
	uiInsightIssuesPageSize = 50
	// uiInsightIssuesMaxOffset bounds how deep a drill-down pages.
	uiInsightIssuesMaxOffset = 10000
	// uiInsightDayFormat is the as_of date a drill-down link carries: the
	// UTC day whose end the chart point measures.
	uiInsightDayFormat = "2006-01-02"
)

// uiInsightStatusOrder is the workflow order statuses are listed in, so a
// drill-down link and its page name a status set the same way every time.
var uiInsightStatusOrder = []model.Status{model.StatusTodo, model.StatusInProgress, model.StatusDone, model.StatusClosed}

// uiInsightIssuesQuery is a drill-down request: which statuses, measured at
// the end of which UTC day (nil for now), in which sprint (zero for the whole
// project), plus the Insights view it came from.
type uiInsightIssuesQuery struct {
	Statuses     []model.Status
	Day          *time.Time
	SprintNumber int
	// View is the Insights range and picked sprint the list goes back to.
	// Its sprint is zero when Insights showed its default sprint, so going
	// back does not mark the page as changed.
	View   projectInsightsQuery
	Offset int
}

// uiInsightView is the Insights view a drill-down link comes from: its range
// and the sprint picked for the sprint chart, empty for the default sprint.
type uiInsightView struct {
	Range     model.InsightRange
	SprintRef string
}

func (q projectInsightsQuery) uiView() uiInsightView {
	view := uiInsightView{Range: q.Range}
	if q.SprintNumber > 0 {
		view.SprintRef = model.SprintRef(q.SprintNumber)
	}
	return view
}

type uiInsightIssuesLink struct {
	Href  string
	HXGet string
}

// uiInsightIssuesData backs the drill-down list under the Insights tab.
type uiInsightIssuesData struct {
	Project model.Project
	Title   string
	// StatusText names the statuses counted when Title is a chart term, such
	// as Scope.
	StatusText string
	When       string
	// Historical is set when the list is measured in the past, so current
	// status badges can differ from the status that was counted.
	Historical bool
	Sprint     *model.Sprint
	SprintRef  string
	Total      int
	Summary    string
	Issues     []uiIssueItem
	Back       uiInsightIssuesLink
	Now        *uiInsightIssuesLink
	Prev       *uiInsightIssuesLink
	Next       *uiInsightIssuesLink
}

func uiParseInsightIssuesQuery(values url.Values) (uiInsightIssuesQuery, error) {
	filter, err := parseProjectInsightsValues(values)
	if err != nil {
		return uiInsightIssuesQuery{}, err
	}
	query := uiInsightIssuesQuery{SprintNumber: filter.SprintNumber, View: projectInsightsQuery{Range: filter.Range}}
	if raw := strings.TrimSpace(values.Get("view_sprint")); raw != "" {
		number, err := parseTypedRef(raw, "sprint")
		if err != nil {
			return uiInsightIssuesQuery{}, fmt.Errorf("view_sprint: %w", err)
		}
		query.View.SprintNumber = number
	}
	wanted := map[model.Status]bool{}
	for _, raw := range values["status"] {
		for _, part := range strings.Split(raw, ",") {
			status := model.Status(strings.ToLower(strings.TrimSpace(part)))
			if status == "" {
				continue
			}
			if !status.Valid() {
				return uiInsightIssuesQuery{}, fmt.Errorf("status must be todo, in_progress, done or closed")
			}
			wanted[status] = true
		}
	}
	for _, status := range uiInsightStatusOrder {
		if wanted[status] {
			query.Statuses = append(query.Statuses, status)
		}
	}
	if len(query.Statuses) == 0 {
		return uiInsightIssuesQuery{}, fmt.Errorf("status must list at least one of todo, in_progress, done, closed")
	}
	if raw := strings.TrimSpace(values.Get("as_of")); raw != "" {
		day, err := time.Parse(uiInsightDayFormat, raw)
		if err != nil {
			return uiInsightIssuesQuery{}, fmt.Errorf("as_of must be a date, YYYY-MM-DD")
		}
		query.Day = &day
	}
	if raw := strings.TrimSpace(values.Get("offset")); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > uiInsightIssuesMaxOffset {
			return uiInsightIssuesQuery{}, fmt.Errorf("offset must be between 0 and %d", uiInsightIssuesMaxOffset)
		}
		query.Offset = offset
	}
	return query, nil
}

func uiInsightStatusParam(statuses []model.Status) string {
	parts := make([]string, len(statuses))
	for i, status := range statuses {
		parts[i] = string(status)
	}
	return strings.Join(parts, ",")
}

// uiInsightIssuesPath links a drill-down. day is an as_of date, or empty for
// now; sprintRef limits the list to one sprint, and view is the Insights view
// to go back to.
func uiInsightIssuesPath(project model.Project, statuses []model.Status, day string, view uiInsightView, sprintRef string, offset int, panel bool) string {
	path := uiProjectPath(project) + "/insights/issues"
	if panel {
		path += "/panel"
	}
	query := url.Values{}
	query.Set("status", uiInsightStatusParam(statuses))
	if day != "" {
		query.Set("as_of", day)
	}
	if sprintRef != "" {
		query.Set("sprint", sprintRef)
	}
	if view.Range != "" && view.Range != model.DefaultInsightRange {
		query.Set("range", string(view.Range))
	}
	if view.SprintRef != "" {
		query.Set("view_sprint", view.SprintRef)
	}
	if offset > 0 {
		query.Set("offset", strconv.Itoa(offset))
	}
	return path + "?" + query.Encode()
}

func uiInsightIssuesLinkFor(project model.Project, statuses []model.Status, day string, view uiInsightView, sprintRef string, offset int) uiInsightIssuesLink {
	return uiInsightIssuesLink{
		Href:  uiInsightIssuesPath(project, statuses, day, view, sprintRef, offset, false),
		HXGet: uiInsightIssuesPath(project, statuses, day, view, sprintRef, offset, true),
	}
}

// uiInsightPointDay is the as_of date for a chart point: the UTC day its
// period closes on. A point measured at midnight closes the day before.
func uiInsightPointDay(point model.ProjectInsightFlowPoint) string {
	return point.PeriodEnd.UTC().Add(-time.Nanosecond).Format(uiInsightDayFormat)
}

// uiInsightStatusTitle names a status set in the charts' own words.
func uiInsightStatusTitle(statuses []model.Status) (string, string) {
	labels := make([]string, len(statuses))
	for i, status := range statuses {
		labels[i] = uiStatusLabel(status)
	}
	listed := strings.Join(labels, ", ")
	if len(labels) > 1 {
		listed = strings.Join(labels[:len(labels)-1], ", ") + " or " + labels[len(labels)-1]
	}
	switch uiInsightStatusParam(statuses) {
	case "todo,in_progress,done":
		return "Scope", listed
	case "in_progress,done":
		return "Started", listed
	case "closed":
		return "Cancelled", listed
	}
	if len(statuses) == 1 {
		return labels[0], ""
	}
	return listed, ""
}

// uiInsightIssuesInstant is the instant a drill-down measures: the end of
// the requested UTC day, never later than now or, for a completed sprint,
// its completion. Historical reports an instant in the past.
func uiInsightIssuesInstant(day *time.Time, sprint *model.Sprint, now time.Time) (time.Time, bool, bool) {
	at := now
	historical := false
	if day != nil {
		if end := day.UTC().AddDate(0, 0, 1); end.Before(at) {
			at, historical = end, true
		}
	}
	atCompletion := false
	if sprint != nil && sprint.CompletedAt != nil && !sprint.CompletedAt.After(at) {
		at, historical, atCompletion = sprint.CompletedAt.UTC(), true, true
	}
	return at, historical, atCompletion
}

func (s *Server) uiBuildInsightIssues(ctx context.Context, r *http.Request, project model.Project, includePrivate bool) (*uiInsightIssuesData, error) {
	query, err := uiParseInsightIssuesQuery(r.URL.Query())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUIBadRequest, err)
	}
	var sprint *model.Sprint
	sprintRef := ""
	if query.SprintNumber > 0 {
		found, err := s.store.GetSprintByProjectNumber(ctx, project.ID, query.SprintNumber)
		if err != nil {
			return nil, err
		}
		sprint = &found
		sprintRef = model.SprintRef(found.Number)
	}
	at, historical, atCompletion := uiInsightIssuesInstant(query.Day, sprint, time.Now().UTC())
	params := store.InsightIssuesParams{
		ProjectID:      project.ID,
		Statuses:       query.Statuses,
		At:             at,
		IncludePrivate: includePrivate,
		Limit:          uiInsightIssuesPageSize,
		Offset:         query.Offset,
	}
	if sprint != nil {
		params.SprintID = &sprint.ID
	}
	result, err := s.store.ListInsightIssues(ctx, params)
	if err != nil {
		return nil, err
	}
	items, err := s.uiIssueItemsWithSubIssueProgress(ctx, result.Issues, project, nil, includePrivate)
	if err != nil {
		return nil, err
	}
	title, statusText := uiInsightStatusTitle(query.Statuses)
	view := query.View.uiView()
	data := &uiInsightIssuesData{
		Project:    project,
		Title:      title,
		StatusText: statusText,
		Historical: historical,
		Sprint:     sprint,
		SprintRef:  sprintRef,
		Total:      result.Total,
		Issues:     items,
		Back: uiInsightIssuesLink{
			Href:  uiProjectInsightsPath(project, view.Range, view.SprintRef, false),
			HXGet: uiProjectInsightsPath(project, view.Range, view.SprintRef, true),
		},
	}
	switch {
	case atCompletion:
		data.When = "At sprint completion, " + at.Format("Jan 2, 2006 15:04") + " UTC"
	case historical:
		data.When = "As of the end of " + at.Add(-time.Nanosecond).Format("Mon, Jan 2, 2006") + " (UTC)"
	default:
		data.When = "Now"
	}
	day := ""
	if query.Day != nil {
		day = query.Day.Format(uiInsightDayFormat)
	}
	// A completed sprint has no "now" to compare with: its last point is the
	// completion itself.
	if historical && !atCompletion {
		now := uiInsightIssuesLinkFor(project, query.Statuses, "", view, sprintRef, 0)
		data.Now = &now
	}
	data.Summary = uiInsightIssuesSummary(result.Total, query.Offset, len(items))
	if query.Offset > 0 {
		prev := uiInsightIssuesLinkFor(project, query.Statuses, day, view, sprintRef, max(query.Offset-uiInsightIssuesPageSize, 0))
		data.Prev = &prev
	}
	if next := query.Offset + uiInsightIssuesPageSize; next < result.Total && next <= uiInsightIssuesMaxOffset {
		link := uiInsightIssuesLinkFor(project, query.Statuses, day, view, sprintRef, next)
		data.Next = &link
	}
	return data, nil
}

func uiInsightIssuesSummary(total, offset, shown int) string {
	count := fmt.Sprintf("%d %s", total, uiInsightPlural(total, "issue", "issues"))
	if shown == 0 || (offset == 0 && shown == total) {
		return count
	}
	return fmt.Sprintf("%s · showing %d–%d", count, offset+1, offset+shown)
}

// uiInsightIssuesBreadcrumb puts a drill-down one step under Insights.
func uiInsightIssuesBreadcrumb(data *uiInsightIssuesData, showOwner bool) uiBreadcrumbData {
	items := uiProjectBreadcrumbItems(data.Project, showOwner)
	items = append(items,
		uiBreadcrumbItem{Label: uiProjectViewLabels["insights"], Href: data.Back.Href, HXGet: data.Back.HXGet},
		uiBreadcrumbItem{Label: data.Title, Current: true},
	)
	return uiBreadcrumbData{Items: items}
}
