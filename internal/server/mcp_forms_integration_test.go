package server_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bradleymackey/track-slash/internal/model"
)

func mcpFormArgs(e *httpEnv, extra map[string]any) map[string]any {
	out := map[string]any{"owner": e.ownerUsername, "key": e.projKey}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// mcpFormSections is formTestSections in the shape the MCP client sends.
func mcpFormSections() []any {
	sections := formTestSections()
	out := make([]any, len(sections))
	for i, section := range sections {
		out[i] = section
	}
	return out
}

func TestMCPFormParity(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	issue := e.mustCreateIssue(t, "Ship 2.3")

	tools, err := session.ListTools(e.ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	want := map[string]bool{
		"track_create_form": false,
		// A connector can get an upload URL for a form it is about to ask.
		"track_create_form_upload_url": false,
		// Reading a file is allowed to anyone who can read the form, so the
		// tool is read-only; there is still no tool that attaches one.
		"track_create_form_file_url": true,
		"track_get_form":             true,
		"track_list_forms":           true,
		"track_list_inbox":           true,
		// The assignee's agent can answer a form, which submits it.
		"track_answer_form":      false,
		"track_acknowledge_form": false,
		"track_cancel_form":      false,
	}
	found := 0
	for _, tool := range tools.Tools {
		if readOnly, ok := want[tool.Name]; ok {
			found++
			if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != readOnly {
				t.Fatalf("%s annotations = %+v, want read-only %v", tool.Name, tool.Annotations, readOnly)
			}
			continue
		}
		// Every form tool is listed above with what it may do. No tool saves
		// answers without submitting, reopens a form, or attaches or removes
		// an answer's file: those stay with the page and REST.
		for _, word := range []string{"form", "answer"} {
			if strings.Contains(tool.Name, word) {
				t.Fatalf("unexpected tool %s: a form tool must be listed above with its read-only hint", tool.Name)
			}
		}
	}
	if found != len(want) {
		t.Fatalf("found %d form tools, want %d", found, len(want))
	}

	created := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{
		"title":        "Release decisions",
		"description":  "Blocked on **you**.",
		"issue":        issue.Identifier,
		"origin_label": "Claude Code · release",
		"origin_url":   "https://example.com/session/1",
		"sections":     mcpFormSections(),
	})), "form")
	if created.Ref != "form-1" || created.Status != model.FormStatusOpen || created.AssigneeID != e.adminID || created.Description != "Blocked on **you**." {
		t.Fatalf("created = %+v", created)
	}
	if created.URL != "/"+e.ownerUsername+"/projects/"+e.projKey+"/forms/form-1" || created.Issue == nil || *created.Issue != issue.Identifier || created.OriginLabel != "Claude Code · release" {
		t.Fatalf("created link/issue/origin = %q %v %q", created.URL, created.Issue, created.OriginLabel)
	}
	// The brief form pairs each question with its answer and leaves the definition out.
	if created.Definition != nil || created.Answers != nil || created.QuestionCount != 3 || created.RequiredCount != 2 || created.RequiredAnswered != 1 {
		t.Fatalf("created brief = %+v, want counts and no definition", created)
	}
	if len(created.Responses) != 3 || created.Responses[0].Selected[0].Label != "TestFlight" || created.Responses[0].ChangedFromDefault {
		t.Fatalf("created responses = %+v", created.Responses)
	}

	// The same form reads back over REST.
	code, body := e.do(t, http.MethodGet, e.formPath("form-1"), nil)
	if got := decode[formJSON](t, body); code != http.StatusOK || got.Title != "Release decisions" || got.Definition == nil {
		t.Fatalf("REST get code = %d form = %+v", code, got)
	}

	// The person answers; the agent reads what they chose.
	if code, body := e.do(t, http.MethodPut, e.formPath("form-1")+"/answers", map[string]any{
		"answers": map[string]any{
			"channel": map[string]any{"selected": []string{"store"}, "note": "Testers are done."},
			"rotated": map[string]any{"checked": true},
		},
		"comment": "Ship on Monday.",
	}); code != http.StatusOK {
		t.Fatalf("save answers code = %d body = %s", code, body)
	}
	if code, body := e.do(t, http.MethodPost, e.formPath("form-1")+"/submit", nil); code != http.StatusOK {
		t.Fatalf("submit code = %d body = %s", code, body)
	}
	got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": "form-1"})), "form")
	if got.Status != model.FormStatusSubmitted || got.Comment != "Ship on Monday." || got.SubmittedVia == nil || *got.SubmittedVia != "api" || got.RequiredAnswered != 2 || got.Definition != nil {
		t.Fatalf("submitted brief = %+v", got)
	}
	channel := got.Responses[0]
	if channel.Selected[0].ID != "store" || channel.Selected[0].Label != "App Store" || channel.Note != "Testers are done." || !channel.ChangedFromDefault {
		t.Fatalf("channel response = %+v, want App Store, changed from the suggestion", channel)
	}
	if rotated := got.Responses[1]; rotated.Checked == nil || !*rotated.Checked || !rotated.Answered {
		t.Fatalf("rotated response = %+v", rotated)
	}

	full := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": "form-1", "include_definition": true})), "form")
	if full.Definition == nil || len(full.Definition.Questions()) != 3 || !full.Answers["rotated"].Checked || len(full.Responses) != 3 {
		t.Fatalf("full form = %+v, want the definition and raw answers too", full)
	}

	resource, err := session.ReadResource(e.ctx, &mcp.ReadResourceParams{URI: "track://form/" + e.ownerUsername + "/" + e.projKey + "/form-1"})
	if err != nil || len(resource.Contents) != 1 {
		t.Fatalf("ReadResource = %+v, %v", resource, err)
	}
	var fromResource formJSON
	if err := json.Unmarshal([]byte(resource.Contents[0].Text), &fromResource); err != nil || fromResource.Ref != "form-1" || fromResource.Definition == nil || len(fromResource.Responses) != 3 {
		t.Fatalf("resource form = %+v, %v", fromResource, err)
	}
	for _, uri := range []string{
		"track://form/" + e.ownerUsername + "/" + e.projKey,
		"track://form/" + e.ownerUsername + "/" + e.projKey + "/form-999",
	} {
		if _, err := session.ReadResource(e.ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Fatalf("ReadResource %s err = nil, want not found", uri)
		}
	}

	second := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Second", "sections": mcpFormSections()})), "form")
	listRefs := func(extra map[string]any) ([]string, *string) {
		t.Helper()
		out := mcpCall(t, e, session, "track_list_forms", mcpFormArgs(e, extra))
		items := decodeMCPField[[]formJSON](t, out, "items")
		refs := make([]string, len(items))
		for i, item := range items {
			refs[i] = item.Ref
			if item.URL == "" || item.Definition != nil {
				t.Fatalf("list row = %+v, want a link and no definition", item)
			}
		}
		return refs, decodeMCPField[*string](t, out, "next_cursor")
	}
	if refs, next := listRefs(nil); !reflect.DeepEqual(refs, []string{"form-2", "form-1"}) || next != nil {
		t.Fatalf("list = %v next = %v", refs, next)
	}
	refs, next := listRefs(map[string]any{"limit": 1})
	if !reflect.DeepEqual(refs, []string{"form-2"}) || next == nil {
		t.Fatalf("page 1 = %v next = %v", refs, next)
	}
	if refs, next := listRefs(map[string]any{"limit": 1, "cursor": *next}); !reflect.DeepEqual(refs, []string{"form-1"}) || next != nil {
		t.Fatalf("page 2 = %v next = %v", refs, next)
	}
	if refs, _ := listRefs(map[string]any{"statuses": []any{"submitted"}}); !reflect.DeepEqual(refs, []string{"form-1"}) {
		t.Fatalf("submitted forms = %v", refs)
	}
	if refs, _ := listRefs(map[string]any{"issue": issue.Identifier}); !reflect.DeepEqual(refs, []string{"form-1"}) {
		t.Fatalf("issue forms = %v", refs)
	}
	if refs, _ := listRefs(map[string]any{"assignee_id": e.adminID.String(), "statuses": []any{"open"}}); !reflect.DeepEqual(refs, []string{"form-2"}) {
		t.Fatalf("admin's open forms = %v", refs)
	}

	picked := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": "form-1"})), "form")
	if picked.Status != model.FormStatusAcknowledged {
		t.Fatalf("acknowledged = %+v", picked)
	}
	cancelled := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_cancel_form", mcpFormArgs(e, map[string]any{"form": second.Ref})), "form")
	if cancelled.Status != model.FormStatusCancelled {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	// Picked up and cancelled are both final.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_cancel_form", mcpFormArgs(e, map[string]any{"form": "form-1"})), "conflict")
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": second.Ref})), "conflict")
}

func TestMCPFormValidationAndPermissions(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	outsider, outsiderToken := e.mustUserToken(t, "mcp-forms-outsider")
	form := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Shared", "sections": mcpFormSections()})), "form")

	create := func(extra map[string]any) map[string]any {
		out := mcpFormArgs(e, map[string]any{"title": "Decisions", "sections": mcpFormSections()})
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
		code string
	}{
		{"create blank title", "track_create_form", create(map[string]any{"title": " "}), "validation_error"},
		{"create no sections", "track_create_form", create(map[string]any{"sections": []any{}}), "validation_error"},
		{"create http origin", "track_create_form", create(map[string]any{"origin_url": "http://example.com"}), "validation_error"},
		{"create malformed issue", "track_create_form", create(map[string]any{"issue": "nope"}), "validation_error"},
		{"create missing issue", "track_create_form", create(map[string]any{"issue": e.projKey + "-999"}), "validation_error"},
		{"create malformed assignee", "track_create_form", create(map[string]any{"assignee_id": "me"}), "validation_error"},
		{"create outsider assignee", "track_create_form", create(map[string]any{"assignee_id": outsider.ID.String()}), "validation_error"},
		{"create unknown project", "track_create_form", map[string]any{"owner": e.ownerUsername, "key": "NOPE", "title": "x", "sections": mcpFormSections()}, "not_found"},
		{"get malformed ref", "track_get_form", mcpFormArgs(e, map[string]any{"form": "whiteboard-1"}), "validation_error"},
		{"get unknown ref", "track_get_form", mcpFormArgs(e, map[string]any{"form": "form-999"}), "not_found"},
		{"get unknown project", "track_get_form", map[string]any{"owner": e.ownerUsername, "key": "NOPE", "form": form.Ref}, "not_found"},
		{"list bad limit", "track_list_forms", mcpFormArgs(e, map[string]any{"limit": -1}), "validation_error"},
		{"list bad cursor", "track_list_forms", mcpFormArgs(e, map[string]any{"cursor": "not-a-cursor!"}), "validation_error"},
		{"list bad status", "track_list_forms", mcpFormArgs(e, map[string]any{"statuses": []any{"done"}}), "validation_error"},
		{"list bad assignee", "track_list_forms", mcpFormArgs(e, map[string]any{"assignee_id": "me"}), "validation_error"},
		{"list bad issue", "track_list_forms", mcpFormArgs(e, map[string]any{"issue": "nope"}), "validation_error"},
		{"list unknown project", "track_list_forms", map[string]any{"owner": e.ownerUsername, "key": "NOPE"}, "not_found"},
		{"acknowledge open form", "track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": form.Ref}), "conflict"},
		{"acknowledge unknown ref", "track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": "form-999"}), "not_found"},
		{"cancel malformed ref", "track_cancel_form", mcpFormArgs(e, map[string]any{"form": "nope"}), "validation_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, session, tc.tool, tc.args), tc.code)
		})
	}

	// A read-only member reads forms but can't create, pick up or cancel one.
	readonly, readonlyToken := e.mustUserToken(t, "mcp-forms-readonly")
	if _, err := e.store.SetProjectMemberRole(e.ctx, e.projectID, readonly.ID, model.ProjectMemberRoleReadonly); err != nil {
		t.Fatalf("SetProjectMemberRole readonly: %v", err)
	}
	readonlySession := mcpConnect(t, e, readonlyToken)
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, readonlySession, "track_get_form", mcpFormArgs(e, map[string]any{"form": form.Ref})), "form"); got.Ref != form.Ref {
		t.Fatalf("readonly get = %+v", got)
	}
	if items := decodeMCPField[[]formJSON](t, mcpCall(t, e, readonlySession, "track_list_forms", mcpFormArgs(e, nil)), "items"); len(items) != 1 {
		t.Fatalf("readonly list = %+v", items)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"track_create_form", create(nil)},
		{"track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": form.Ref})},
		{"track_cancel_form", mcpFormArgs(e, map[string]any{"form": form.Ref})},
		// The form is addressed to someone else, so it is not theirs to answer.
		{"track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{"rotated": map[string]any{"checked": true}}})},
	} {
		requireMCPErrorCode(t, mcpCallExpectError(t, e, readonlySession, tc.tool, tc.args), "forbidden")
	}

	formTools := func(ref string) []struct {
		tool string
		args map[string]any
	} {
		return []struct {
			tool string
			args map[string]any
		}{
			{"track_list_forms", mcpFormArgs(e, nil)},
			{"track_create_form", create(nil)},
			{"track_get_form", mcpFormArgs(e, map[string]any{"form": ref})},
			{"track_acknowledge_form", mcpFormArgs(e, map[string]any{"form": ref})},
			{"track_cancel_form", mcpFormArgs(e, map[string]any{"form": ref})},
			{"track_answer_form", mcpFormArgs(e, map[string]any{"form": ref, "answers": map[string]any{"rotated": map[string]any{"checked": true}}})},
		}
	}
	formURI := "track://form/" + e.ownerUsername + "/" + e.projKey + "/" + form.Ref

	// An outsider of a private project is refused as by any of its tools.
	outsiderSession := mcpConnect(t, e, outsiderToken)
	for _, ref := range []string{form.Ref, "form-999"} {
		for _, tc := range formTools(ref) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, outsiderSession, tc.tool, tc.args), "forbidden")
		}
	}
	if _, err := outsiderSession.ReadResource(e.ctx, &mcp.ReadResourceParams{URI: formURI}); err == nil {
		t.Fatal("outsider ReadResource err = nil, want forbidden")
	}

	// Someone who reads a public project without being a member is told
	// nothing is there, for a form that exists and one that doesn't.
	e.makeProjectPublic(t)
	if got := decodeMCPField[model.Project](t, mcpCall(t, e, outsiderSession, "track_get_project", mcpFormArgs(e, nil)), "project"); got.ID != e.projectID {
		t.Fatalf("public viewer reads the project = %+v", got)
	}
	for _, ref := range []string{form.Ref, "form-999"} {
		for _, tc := range formTools(ref) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, outsiderSession, tc.tool, tc.args), "not_found")
		}
	}
	if _, err := outsiderSession.ReadResource(e.ctx, &mcp.ReadResourceParams{URI: formURI}); err == nil {
		t.Fatal("public viewer ReadResource err = nil, want not found")
	}

	// The form is untouched by everything refused above.
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": form.Ref})), "form"); got.Status != model.FormStatusOpen {
		t.Fatalf("form after refusals = %+v", got)
	}
}

// The assignee's agent answers a form through MCP: one call saves the answers
// and submits, and the form records that MCP submitted it.
func TestMCPAnswerForm(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	form := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Release decisions", "sections": mcpFormSections()})), "form")
	answer := func(extra map[string]any) map[string]any {
		out := mcpFormArgs(e, map[string]any{"form": form.Ref})
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	getFull := func() formJSON {
		t.Helper()
		return decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", answer(map[string]any{"include_definition": true})), "form")
	}

	// The form shows up as waiting on the caller.
	if inbox := decodeMCPField[[]formJSON](t, mcpCall(t, e, session, "track_list_inbox", map[string]any{}), "items"); len(inbox) != 1 || inbox[0].Ref != form.Ref {
		t.Fatalf("inbox = %+v, want the new form", inbox)
	}

	// A call that leaves a required question unanswered names it and saves
	// nothing, so the open form holds nothing the agent wrote.
	for name, args := range map[string]map[string]any{
		"no answers": answer(nil),
		"some answers": answer(map[string]any{
			"answers": map[string]any{
				"channel": map[string]any{"selected": []string{"other"}, "other": "Direct download"},
				"notes":   map[string]any{"text": "Bug fixes."},
			},
			"comment": "Ship on Monday.",
		}),
	} {
		out := mcpCallExpectError(t, e, session, "track_answer_form", args)
		requireMCPErrorCode(t, out, "validation_error")
		if !strings.Contains(string(out["error"]), "rotated") {
			t.Fatalf("%s: incomplete answer = %s, want the missing question named", name, out["error"])
		}
		open := getFull()
		if open.Status != model.FormStatusOpen || open.SubmittedVia != nil || open.Comment != "" || len(open.Answers) != 1 || open.Responses[0].Selected[0].ID != "testflight" || open.Responses[2].Text != "" {
			t.Fatalf("%s: form after a refused answer = %+v, want it open and unchanged", name, open)
		}
	}

	// One call answers and submits. A question left out keeps its suggested
	// answer, and files named in the input are ignored.
	submitted := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_answer_form", answer(map[string]any{
		"answers": map[string]any{
			"rotated": map[string]any{"checked": true},
			"notes":   map[string]any{"text": " Bug fixes. ", "note": "Short this time.", "files": []string{"object-1"}},
		},
		"comment": "Ship on Monday.",
	})), "form")
	if submitted.Status != model.FormStatusSubmitted || submitted.SubmittedVia == nil || *submitted.SubmittedVia != "mcp" || submitted.RequiredAnswered != 2 || submitted.Comment != "Ship on Monday." || submitted.Definition != nil {
		t.Fatalf("submitted = %+v, want a brief form submitted through mcp", submitted)
	}
	if channel, rotated, notes := submitted.Responses[0], submitted.Responses[1], submitted.Responses[2]; channel.Selected[0].ID != "testflight" || channel.ChangedFromDefault ||
		rotated.Checked == nil || !*rotated.Checked || notes.Text != "Bug fixes." || notes.Note != "Short this time." || len(notes.Files) != 0 {
		t.Fatalf("submitted responses = %+v", submitted.Responses)
	}
	// REST reads the same record of how it was submitted.
	code, body := e.do(t, http.MethodGet, e.formPath(form.Ref), nil)
	if got := decode[formJSON](t, body); code != http.StatusOK || got.SubmittedVia == nil || *got.SubmittedVia != "mcp" || !got.Answers["rotated"].Checked || len(got.Answers["notes"].Files) != 0 {
		t.Fatalf("REST get code = %d form = %+v", code, got)
	}
	if inbox := decodeMCPField[[]formJSON](t, mcpCall(t, e, session, "track_list_inbox", map[string]any{}), "items"); len(inbox) != 0 {
		t.Fatalf("inbox after the answer = %+v, want it empty", inbox)
	}

	// A submitted form can't be answered again, with or without new answers.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(nil)), "conflict")
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(map[string]any{"comment": "Too late."})), "conflict")
	if got := getFull(); got.Comment != "Ship on Monday." || got.SubmittedVia == nil || *got.SubmittedVia != "mcp" {
		t.Fatalf("form after refused second answers = %+v", got)
	}

	// Only the person reopens it, with their own credentials. The agent can
	// then answer it again: with no arguments it accepts the answers as they
	// stand.
	if code, body := e.do(t, http.MethodPost, e.formPath(form.Ref)+"/reopen", nil); code != http.StatusOK {
		t.Fatalf("REST reopen code = %d body = %s", code, body)
	}
	again := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_answer_form", answer(nil)), "form")
	if again.Status != model.FormStatusSubmitted || again.SubmittedVia == nil || *again.SubmittedVia != "mcp" || again.Comment != "Ship on Monday." || again.Responses[2].Text != "Bug fixes." {
		t.Fatalf("answered again = %+v", again)
	}

	// A form that was picked up, or cancelled, can't be answered.
	mcpCall(t, e, session, "track_acknowledge_form", answer(nil))
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(nil)), "conflict")
	cancelled := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Dropped", "sections": mcpFormSections()})), "form")
	mcpCall(t, e, session, "track_cancel_form", mcpFormArgs(e, map[string]any{"form": cancelled.Ref}))
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", mcpFormArgs(e, map[string]any{
		"form": cancelled.Ref, "answers": map[string]any{"rotated": map[string]any{"checked": true}},
	})), "conflict")
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": cancelled.Ref})), "form"); got.Status != model.FormStatusCancelled || got.SubmittedVia != nil || got.RequiredAnswered != 1 {
		t.Fatalf("cancelled form after a refused answer = %+v", got)
	}
}

func TestMCPAnswerFormValidationAndAssignee(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	form := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Mine", "sections": mcpFormSections()})), "form")
	ticked := map[string]any{"rotated": map[string]any{"checked": true}}
	with := func(extra map[string]any) map[string]any {
		answers := map[string]any{"rotated": map[string]any{"checked": true}}
		for k, v := range extra {
			answers[k] = v
		}
		return mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": answers})
	}

	// Each refused call would otherwise have been complete enough to submit.
	for _, tc := range []struct {
		name string
		args map[string]any
		code string
	}{
		{"unknown question", with(map[string]any{"nope": map[string]any{"text": "x"}}), "validation_error"},
		{"unknown option", with(map[string]any{"channel": map[string]any{"selected": []string{"carrier-pigeon"}}}), "validation_error"},
		{"two options for one choice", with(map[string]any{"channel": map[string]any{"selected": []string{"store", "testflight"}}}), "validation_error"},
		{"wrong kind of answer", with(map[string]any{"notes": map[string]any{"checked": true}}), "validation_error"},
		{"long comment", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": ticked, "comment": strings.Repeat("x", model.FormMaxCommentLength+1)}), "validation_error"},
		{"malformed ref", mcpFormArgs(e, map[string]any{"form": "nope", "answers": ticked}), "validation_error"},
		{"unknown ref", mcpFormArgs(e, map[string]any{"form": "form-999", "answers": ticked}), "not_found"},
		{"unknown project", map[string]any{"owner": e.ownerUsername, "key": "NOPE", "form": form.Ref, "answers": ticked}, "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", tc.args), tc.code)
		})
	}

	// A member with write access still can't answer a form addressed to
	// someone else, and is told why.
	_, memberToken := e.mustProjectMemberToken(t, "mcp-forms-member")
	memberSession := mcpConnect(t, e, memberToken)
	out := mcpCallExpectError(t, e, memberSession, "track_answer_form", with(nil))
	requireMCPErrorCode(t, out, "forbidden")
	if !strings.Contains(string(out["error"]), "only the form's assignee can answer it") {
		t.Fatalf("answer by another member = %s, want the reason", out["error"])
	}
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "include_definition": true})), "form"); got.Status != model.FormStatusOpen || len(got.Answers) != 1 {
		t.Fatalf("form after every refusal = %+v, want it untouched", got)
	}

	// A read-only member answers a form addressed to them: answering your own
	// form is not a project write.
	readonly, readonlyToken := e.mustUserToken(t, "mcp-forms-readonly-assignee")
	if _, err := e.store.SetProjectMemberRole(e.ctx, e.projectID, readonly.ID, model.ProjectMemberRoleReadonly); err != nil {
		t.Fatalf("SetProjectMemberRole readonly: %v", err)
	}
	theirs := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Theirs", "assignee_id": readonly.ID.String(), "sections": mcpFormSections()})), "form")
	// The member who asked can't answer it for them.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", mcpFormArgs(e, map[string]any{"form": theirs.Ref, "answers": ticked})), "forbidden")
	readonlySession := mcpConnect(t, e, readonlyToken)
	done := decodeMCPField[formJSON](t, mcpCall(t, e, readonlySession, "track_answer_form", mcpFormArgs(e, map[string]any{"form": theirs.Ref, "answers": ticked})), "form")
	if done.Status != model.FormStatusSubmitted || done.SubmittedVia == nil || *done.SubmittedVia != "mcp" {
		t.Fatalf("read-only assignee's answer = %+v", done)
	}
}

// An assignee who has left the project, or was blocked from it, can no longer
// answer the form they were asked, and learns no more than any outsider.
func TestMCPAnswerFormNeedsTheAssigneeToStillBeAMember(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	gone, goneToken := e.mustProjectMemberToken(t, "mcp-forms-gone")
	blocked, blockedToken := e.mustProjectMemberToken(t, "mcp-forms-blocked")
	ask := func(title string, assignee model.User) formJSON {
		t.Helper()
		return decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": title, "assignee_id": assignee.ID.String(), "sections": mcpFormSections()})), "form")
	}
	forGone, forBlocked := ask("For the one who left", gone), ask("For the one who was blocked", blocked)
	answer := func(ref string) map[string]any {
		return mcpFormArgs(e, map[string]any{"form": ref, "answers": map[string]any{"rotated": map[string]any{"checked": true}}})
	}

	if err := e.store.RevokeProjectAccess(e.ctx, e.projectID, gone.ID); err != nil {
		t.Fatalf("RevokeProjectAccess: %v", err)
	}
	if _, err := e.store.BlockProjectUser(e.ctx, e.projectID, blocked.ID, e.adminID); err != nil {
		t.Fatalf("BlockProjectUser: %v", err)
	}
	goneSession, blockedSession := mcpConnect(t, e, goneToken), mcpConnect(t, e, blockedToken)

	// On a private project both are refused as by any of its tools.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, goneSession, "track_answer_form", answer(forGone.Ref)), "forbidden")
	requireMCPErrorCode(t, mcpCallExpectError(t, e, blockedSession, "track_answer_form", answer(forBlocked.Ref)), "forbidden")

	// On a public project the one who left reads it like anyone, and is told
	// their form isn't there, as for one that never existed. The blocked one
	// stays refused.
	e.makeProjectPublic(t)
	for _, ref := range []string{forGone.Ref, "form-999"} {
		requireMCPErrorCode(t, mcpCallExpectError(t, e, goneSession, "track_answer_form", answer(ref)), "not_found")
	}
	requireMCPErrorCode(t, mcpCallExpectError(t, e, blockedSession, "track_answer_form", answer(forBlocked.Ref)), "forbidden")

	for _, form := range []formJSON{forGone, forBlocked} {
		if got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": form.Ref})), "form"); got.Status != model.FormStatusOpen || got.RequiredAnswered != 1 {
			t.Fatalf("%s after the refusals = %+v, want it open and unanswered", form.Ref, got)
		}
	}
}

// A connector answers for its user through MCP only, where answering submits
// and the form is marked as submitted through MCP. REST goes on refusing it
// every step, so nothing a connector wrote sits on an open form, and a form
// marked web or api was submitted with the person's own session or API token.
func TestMCPConnectorAnswersAFormOnlyThroughMCP(t *testing.T) {
	t.Parallel()
	e := newOAuthHTTPEnv(t)
	tokens := e.exchange(t, e.approve(t, nil))
	connector, _ := tokens["access_token"].(string)
	session := mcpConnect(t, e.httpEnv, connector)

	form := decodeMCPField[formJSON](t, mcpCall(t, e.httpEnv, session, "track_create_form", mcpFormArgs(e.httpEnv, map[string]any{"title": "Agent to agent", "sections": mcpFormSections()})), "form")
	if form.AssigneeID != e.user.ID {
		t.Fatalf("form assignee = %s, want the connector's user", form.AssigneeID)
	}
	refusedOnREST := func(step string) {
		t.Helper()
		for _, tc := range []struct {
			method string
			action string
			body   any
		}{
			{http.MethodPut, "/answers", map[string]any{"answers": map[string]any{"notes": map[string]any{"text": "from REST"}}}},
			{http.MethodPost, "/submit", nil},
			{http.MethodPost, "/reopen", nil},
		} {
			code, body := e.doWithToken(t, connector, tc.method, e.formPath(form.Ref)+tc.action, tc.body)
			if code != http.StatusForbidden || !strings.Contains(string(body), "connected applications cannot answer forms") {
				t.Fatalf("%s: connector %s code = %d body = %s, want 403", step, tc.action, code, body)
			}
		}
	}
	refusedOnREST("open form")

	submitted := decodeMCPField[formJSON](t, mcpCall(t, e.httpEnv, session, "track_answer_form", mcpFormArgs(e.httpEnv, map[string]any{
		"form":    form.Ref,
		"answers": map[string]any{"rotated": map[string]any{"checked": true}},
	})), "form")
	if submitted.Status != model.FormStatusSubmitted || submitted.SubmittedVia == nil || *submitted.SubmittedVia != "mcp" {
		t.Fatalf("connector's answer = %+v, want submitted through mcp", submitted)
	}
	// The connector can't reopen what it submitted, by either surface.
	refusedOnREST("submitted form")
	if got := e.mustGetForm(t, e.sessionToken, form.Ref); got.Status != model.FormStatusSubmitted || got.SubmittedVia == nil || *got.SubmittedVia != "mcp" || got.Answers["notes"].Text != "" {
		t.Fatalf("form after the connector's REST attempts = %+v", got)
	}

	// The person can take the form back: they reopen it with their own token
	// and submit it, and it is then theirs.
	if code, body := e.doWithToken(t, e.sessionToken, http.MethodPost, e.formPath(form.Ref)+"/reopen", nil); code != http.StatusOK {
		t.Fatalf("person's reopen code = %d body = %s", code, body)
	}
	if got := e.mustSubmitForm(t, e.sessionToken, form.Ref); got.SubmittedVia == nil || *got.SubmittedVia != "api" {
		t.Fatalf("person's submit = %+v, want submitted through api", got)
	}
}
