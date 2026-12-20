package server_test

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/realtime"
	"github.com/bradleymackey/track-slash/internal/server"
	"github.com/bradleymackey/track-slash/internal/store"
)

var liveRefreshURL = regexp.MustCompile(`<section data-live-refresh [^>]*data-refresh-url="([^"]+)"`)

// A change made in another session reaches a reader's open sprint board. The
// project topic carries the issue's event, with IDs only, and the board
// fetched again from the URL it names shows the new counts.
func TestUISprintBoardFollowsAnotherSession(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	hub := realtime.NewHub()
	ts := httptest.NewServer(server.New(e.store, hub, nil).Router())
	t.Cleanup(ts.Close)

	sprint := insightsActiveSprint(t, e, "Live sprint")
	sprintID := sprint.ID
	issue, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: "quillwort live issue"})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if _, err := e.store.UpdateIssue(e.ctx, issue.ID, store.UpdateIssueParams{SprintID: &sprintID}); err != nil {
		t.Fatalf("assign sprint: %v", err)
	}
	_, memberToken := e.mustProjectMemberToken(t, "live-member")
	session, err := e.store.CreateAuthToken(e.ctx, store.CreateAuthTokenParams{
		UserID: e.adminID,
		Kind:   model.AuthTokenKindSession,
		Name:   "live board",
	})
	if err != nil {
		t.Fatalf("CreateAuthToken session: %v", err)
	}
	cookie := uiCookieNameForTest + "=" + session.RawToken
	get := func(path string) string {
		t.Helper()
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Cookie", cookie)
		req.Header.Set("HX-Request", "true")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer res.Body.Close()
		body := readBody(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s code = %d body = %s", path, res.StatusCode, body)
		}
		return body
	}

	board := get(e.projectPath() + "/sprint")
	if got := sprintProgressText(t, board); !strings.HasPrefix(got, "0 of 1 done") {
		t.Fatalf("board progress before = %q", got)
	}
	match := liveRefreshURL.FindStringSubmatch(board)
	if match == nil {
		t.Fatalf("board does not follow the project's changes: %s", board)
	}
	refresh := html.UnescapeString(match[1])
	if refresh != e.projectPath()+"/sprint/panel" {
		t.Fatalf("refresh URL = %q", refresh)
	}

	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/realtime", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{cookie}, "Origin": []string{ts.URL}},
	})
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	send := func(topic string) {
		t.Helper()
		msg, _ := json.Marshal(map[string]string{"action": "subscribe", "topic": topic})
		if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
			t.Fatalf("subscribe %s: %v", topic, err)
		}
	}
	type wire struct {
		Type      string     `json:"type"`
		Entity    string     `json:"entity"`
		ID        uuid.UUID  `json:"id"`
		ProjectID *uuid.UUID `json:"project_id"`
	}
	readUntil := func(what string, ok func(wire, []byte) bool) {
		t.Helper()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("waiting for %s: %v", what, err)
			}
			var msg wire
			if err := json.Unmarshal(data, &msg); err != nil {
				t.Fatalf("message %s: %v", data, err)
			}
			if ok(msg, data) {
				return
			}
		}
	}
	// Only a refused subscription gets a reply, so the reply to a missing
	// topic shows the project subscription before it is in place.
	send(realtime.ProjectTopic(e.projectID))
	send(realtime.IssueTopic(uuid.New()))
	readUntil("the missing topic's reply", func(wire, []byte) bool { return true })
	// The listener asks subscribers to fetch again once it is listening,
	// which is also when a change can first reach them.
	listenCtx, stopListening := context.WithCancel(e.ctx)
	t.Cleanup(stopListening)
	go realtime.NewListener(e.dbURL, hub).Run(listenCtx)
	readUntil("resync", func(msg wire, _ []byte) bool { return msg.Type == "resync" })

	// Another member finishes the issue through the API.
	code, body := e.doWithToken(t, memberToken, http.MethodPatch, e.issuePath(issue), map[string]any{"status": "done"})
	if code != http.StatusOK {
		t.Fatalf("member update code = %d body = %s", code, body)
	}
	readUntil("the issue's event", func(msg wire, data []byte) bool {
		if msg.Entity != string(realtime.EntityIssue) || msg.ID != issue.ID {
			return false
		}
		if msg.ProjectID == nil || *msg.ProjectID != e.projectID || strings.Contains(string(data), issue.Title) {
			t.Fatalf("issue event = %s", data)
		}
		return true
	})

	after := get(refresh)
	if got := sprintProgressText(t, after); !strings.HasPrefix(got, "1 of 1 done") {
		t.Fatalf("board progress after = %q", got)
	}
	if !liveRefreshURL.MatchString(after) {
		t.Fatalf("refreshed board stopped following changes: %s", after)
	}
}

// A member removed from a private project loses its charts and counts at
// once. The board's progress, Insights, the lists behind a chart point and
// the header search all answer as they would for a project they never had.
func TestUIRemovedMemberLosesChartsAndSearch(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	project := e.projectPath()
	sprint := insightsActiveSprint(t, e, "Removal sprint")
	sprintID := sprint.ID
	issue, err := e.store.CreateIssue(e.ctx, store.CreateIssueParams{ProjectID: e.projectID, Title: "marramgrass sprint issue"})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if _, err := e.store.UpdateIssue(e.ctx, issue.ID, store.UpdateIssueParams{SprintID: &sprintID}); err != nil {
		t.Fatalf("assign sprint: %v", err)
	}
	member, memberToken := e.mustProjectMemberToken(t, "charts-member")
	drill := project + "/insights/issues?status=todo&sprint=" + sprint.Ref

	if got := sprintProgressText(t, e.uiGet(t, project+"/sprint", memberToken)); !strings.HasPrefix(got, "0 of 1 done") {
		t.Fatalf("member board progress = %q", got)
	}
	if body := e.uiGet(t, project+"/insights", memberToken); !strings.Contains(body, "data-insight-chart") {
		t.Fatalf("member Insights has no charts: %s", body)
	}
	if body := e.uiGet(t, drill, memberToken); !strings.Contains(body, issue.Identifier) {
		t.Fatalf("member drill-down missing %s: %s", issue.Identifier, body)
	}
	if body := e.uiGet(t, "/search/palette?q=marramgrass", memberToken); !strings.Contains(body, issue.Identifier) {
		t.Fatalf("member search missing %s: %s", issue.Identifier, body)
	}

	if err := e.store.RevokeProjectAccess(e.ctx, e.projectID, member.ID); err != nil {
		t.Fatalf("RevokeProjectAccess: %v", err)
	}
	_, strangerToken := e.mustUserToken(t, "charts-stranger")
	get := func(path, token string) (int, string) {
		t.Helper()
		res := e.uiDoNoRedirect(t, http.MethodGet, path, token, nil)
		defer res.Body.Close()
		return res.StatusCode, readBody(t, res)
	}
	for _, path := range []string{
		project + "/sprint", project + "/sprint/panel",
		project + "/insights", project + "/insights/panel",
		drill,
	} {
		code, body := get(path, memberToken)
		strangerCode, strangerBody := get(path, strangerToken)
		if code == http.StatusOK || code != strangerCode || body != strangerBody {
			t.Fatalf("removed member GET %s = %d %q, someone who was never a member = %d %q", path, code, body, strangerCode, strangerBody)
		}
	}
	if body := e.uiGet(t, "/search/palette?q=marramgrass", memberToken); strings.Contains(body, issue.Identifier) {
		t.Fatalf("removed member search still finds %s: %s", issue.Identifier, body)
	}
}
