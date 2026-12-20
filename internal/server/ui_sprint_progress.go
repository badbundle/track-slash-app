package server

import (
	"fmt"
	"strings"

	"github.com/bradleymackey/track-slash/internal/model"
)

// uiSprintProgressID names the active sprint's chart on the sprint board, so
// it never shares an id with the Insights sprint burn-up.
const uiSprintProgressID = "sprint-progress"

// uiSprintProgressData is the active sprint's burn-up above its board: one
// summary line that expands to the Insights sprint burn-up chart, drawn
// compact. Chart is nil when there is nothing to plot yet; Message says why.
type uiSprintProgressData struct {
	Summary       string
	Note          string
	Chart         *uiInsightChart
	Message       string
	InsightsHref  string
	InsightsHXGet string
}

// uiBuildSprintProgress turns the active sprint's burn-up into the board
// summary. The counts come from the same burn-up Insights draws for this
// viewer, so the two never disagree.
func uiBuildSprintProgress(project model.Project, burnup *model.ProjectInsightSprintBurnup) *uiSprintProgressData {
	if burnup == nil {
		return nil
	}
	data := &uiSprintProgressData{
		InsightsHref:  uiProjectInsightsPath(project, "", burnup.Ref, false),
		InsightsHXGet: uiProjectInsightsPath(project, "", burnup.Ref, true),
	}
	if len(burnup.Points) == 0 {
		data.Summary = "Not started"
		data.Message = "The sprint has not started yet."
		return data
	}
	last := burnup.Points[len(burnup.Points)-1]
	if last.Scope == 0 {
		data.Summary = "No issues"
		data.Message = "No issues are in this sprint yet. Add one to start its burn-up."
		return data
	}
	parts := []string{
		fmt.Sprintf("%d of %d done", last.Completed, last.Scope),
		fmt.Sprintf("%d left", last.Scope-last.Completed),
	}
	if change := burnup.ScopeChange; change != nil {
		if change.Added > 0 {
			parts = append(parts, fmt.Sprintf("%d added", change.Added))
		}
		if change.Removed > 0 {
			parts = append(parts, fmt.Sprintf("%d removed", change.Removed))
		}
	}
	data.Summary = strings.Join(parts, " · ")
	if len(burnup.Points) < 2 {
		data.Message = "The sprint started today; its chart appears after the first full day."
		return data
	}
	insights := model.ProjectInsights{
		Range:   model.DefaultInsightRange,
		Sprints: model.ProjectInsightSprints{Enabled: true, Burnup: burnup},
	}
	chart := uiInsightSprintBurnupChart(project, insights, uiInsightView{Range: insights.Range})
	chart.ID = uiSprintProgressID + "-chart"
	chart.Title = "Sprint progress"
	chart.Compact = true
	chart.Sprints = nil
	chart.SprintPicker = ""
	chart.Stats = nil
	data.Chart = &chart
	return data
}

// uiSprintProgressNote explains a sprint shown without planned dates: its
// chart runs from when it started to today.
func uiSprintProgressNote(sprint *model.Sprint) string {
	if sprint == nil || sprint.EndDate != nil {
		return ""
	}
	return "No end date, so the chart runs from the sprint's start to today."
}
