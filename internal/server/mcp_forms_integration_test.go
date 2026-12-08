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
		// The assignee's agent can answer a form and reopen it.
		"track_answer_form":      false,
		"track_reopen_form":      false,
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
		// Every form tool is listed above with what it may do. Answer files
		// stay with the browser and REST: no tool attaches or removes one.
		if strings.Contains(tool.Name, "form") {
			t.Fatalf("unexpected form tool %s: add it to the list above with its read-only hint", tool.Name)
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
		{"track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "submit": true})},
		{"track_reopen_form", mcpFormArgs(e, map[string]any{"form": form.Ref})},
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
			{"track_answer_form", mcpFormArgs(e, map[string]any{"form": ref, "submit": true})},
			{"track_reopen_form", mcpFormArgs(e, map[string]any{"form": ref})},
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

// The assignee's agent answers a form through MCP: it saves answers, submits,
// reopens and submits again, and the form records that MCP submitted it.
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

	// The form shows up as waiting on the caller.
	if inbox := decodeMCPField[[]formJSON](t, mcpCall(t, e, session, "track_list_inbox", map[string]any{}), "items"); len(inbox) != 1 || inbox[0].Ref != form.Ref {
		t.Fatalf("inbox = %+v, want the new form", inbox)
	}

	// Saving answers leaves the form open. A question left out keeps its
	// suggested answer.
	saved := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_answer_form", answer(map[string]any{
		"answers": map[string]any{"notes": map[string]any{"text": " Bug fixes. ", "note": "Short this time."}},
		"comment": "Ship on Monday.",
	})), "form")
	if saved.Status != model.FormStatusOpen || saved.SubmittedVia != nil || saved.Comment != "Ship on Monday." || saved.RequiredAnswered != 1 {
		t.Fatalf("saved = %+v, want an open form with its comment", saved)
	}
	if channel, notes := saved.Responses[0], saved.Responses[2]; channel.Selected[0].ID != "testflight" || channel.ChangedFromDefault || notes.Text != "Bug fixes." || notes.Note != "Short this time." {
		t.Fatalf("saved responses = %+v", saved.Responses)
	}

	// Submitting needs every required question answered. What was saved stays.
	out := mcpCallExpectError(t, e, session, "track_answer_form", answer(map[string]any{
		"answers": map[string]any{"channel": map[string]any{"selected": []string{"other"}, "other": "Direct download"}},
		"submit":  true,
	}))
	requireMCPErrorCode(t, out, "validation_error")
	if !strings.Contains(string(out["error"]), "rotated") {
		t.Fatalf("incomplete submit = %s, want the missing question named", out["error"])
	}
	open := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", answer(nil)), "form")
	if open.Status != model.FormStatusOpen || open.Responses[0].Other != "Direct download" || open.Comment != "Ship on Monday." {
		t.Fatalf("form after a refused submit = %+v, want it open with the answers saved", open)
	}

	// The last answer and the submit go in one call.
	submitted := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_answer_form", answer(map[string]any{
		"answers": map[string]any{"rotated": map[string]any{"checked": true}},
		"submit":  true,
	})), "form")
	if submitted.Status != model.FormStatusSubmitted || submitted.SubmittedVia == nil || *submitted.SubmittedVia != "mcp" || submitted.RequiredAnswered != 2 {
		t.Fatalf("submitted = %+v, want submitted through mcp", submitted)
	}
	// REST reads the same record of how it was submitted.
	code, body := e.do(t, http.MethodGet, e.formPath(form.Ref), nil)
	if got := decode[formJSON](t, body); code != http.StatusOK || got.SubmittedVia == nil || *got.SubmittedVia != "mcp" || !got.Answers["rotated"].Checked {
		t.Fatalf("REST get code = %d form = %+v", code, got)
	}
	if inbox := decodeMCPField[[]formJSON](t, mcpCall(t, e, session, "track_list_inbox", map[string]any{}), "items"); len(inbox) != 0 {
		t.Fatalf("inbox after submit = %+v, want it empty", inbox)
	}

	// A submitted form's answers can't change until it is reopened.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(map[string]any{"comment": "Too late."})), "conflict")
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(map[string]any{"submit": true})), "conflict")

	reopened := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_reopen_form", answer(nil)), "form")
	if reopened.Status != model.FormStatusOpen || reopened.SubmittedVia != nil || reopened.Responses[1].Checked == nil || !*reopened.Responses[1].Checked {
		t.Fatalf("reopened = %+v, want it open with its answers kept", reopened)
	}
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_reopen_form", answer(nil)), "conflict")

	// Submit alone accepts the answers as they stand.
	again := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_answer_form", answer(map[string]any{"submit": true})), "form")
	if again.Status != model.FormStatusSubmitted || again.SubmittedVia == nil || *again.SubmittedVia != "mcp" || again.Comment != "Ship on Monday." {
		t.Fatalf("submitted again = %+v", again)
	}

	// Once the form is picked up it can be neither answered nor reopened.
	mcpCall(t, e, session, "track_acknowledge_form", answer(nil))
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", answer(map[string]any{"submit": true})), "conflict")
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_reopen_form", answer(nil)), "conflict")
}

func TestMCPAnswerFormValidationAndAssignee(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	form := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Mine", "sections": mcpFormSections()})), "form")

	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
		code string
	}{
		{"answer nothing", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref}), "validation_error"},
		{"answer empty answers", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{}}), "validation_error"},
		{"answer unknown question", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{"nope": map[string]any{"text": "x"}}}), "validation_error"},
		{"answer unknown option", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{"channel": map[string]any{"selected": []string{"carrier-pigeon"}}}}), "validation_error"},
		{"answer wrong kind", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{"rotated": map[string]any{"text": "yes"}}}), "validation_error"},
		{"answer long comment", "track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "comment": strings.Repeat("x", model.FormMaxCommentLength+1)}), "validation_error"},
		{"answer malformed ref", "track_answer_form", mcpFormArgs(e, map[string]any{"form": "nope", "submit": true}), "validation_error"},
		{"answer unknown ref", "track_answer_form", mcpFormArgs(e, map[string]any{"form": "form-999", "submit": true}), "not_found"},
		{"answer unknown project", "track_answer_form", map[string]any{"owner": e.ownerUsername, "key": "NOPE", "form": form.Ref, "submit": true}, "not_found"},
		{"reopen open form", "track_reopen_form", mcpFormArgs(e, map[string]any{"form": form.Ref}), "conflict"},
		{"reopen malformed ref", "track_reopen_form", mcpFormArgs(e, map[string]any{"form": "nope"}), "validation_error"},
		{"reopen unknown ref", "track_reopen_form", mcpFormArgs(e, map[string]any{"form": "form-999"}), "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireMCPErrorCode(t, mcpCallExpectError(t, e, session, tc.tool, tc.args), tc.code)
		})
	}

	// A member with write access still can't answer a form addressed to
	// someone else, and is told why.
	_, memberToken := e.mustProjectMemberToken(t, "mcp-forms-member")
	memberSession := mcpConnect(t, e, memberToken)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"track_answer_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "answers": map[string]any{"rotated": map[string]any{"checked": true}}, "submit": true})},
		{"track_reopen_form", mcpFormArgs(e, map[string]any{"form": form.Ref})},
	} {
		out := mcpCallExpectError(t, e, memberSession, tc.tool, tc.args)
		requireMCPErrorCode(t, out, "forbidden")
		if !strings.Contains(string(out["error"]), "only the form's assignee can answer it") {
			t.Fatalf("%s by another member = %s, want the reason", tc.tool, out["error"])
		}
	}
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_get_form", mcpFormArgs(e, map[string]any{"form": form.Ref, "include_definition": true})), "form"); got.Status != model.FormStatusOpen || got.Answers["rotated"].Checked {
		t.Fatalf("form after another member's attempts = %+v, want it untouched", got)
	}

	// A read-only member answers a form addressed to them: answering your own
	// form is not a project write.
	readonly, readonlyToken := e.mustUserToken(t, "mcp-forms-readonly-assignee")
	if _, err := e.store.SetProjectMemberRole(e.ctx, e.projectID, readonly.ID, model.ProjectMemberRoleReadonly); err != nil {
		t.Fatalf("SetProjectMemberRole readonly: %v", err)
	}
	theirs := decodeMCPField[formJSON](t, mcpCall(t, e, session, "track_create_form", mcpFormArgs(e, map[string]any{"title": "Theirs", "assignee_id": readonly.ID.String(), "sections": mcpFormSections()})), "form")
	readonlySession := mcpConnect(t, e, readonlyToken)
	done := decodeMCPField[formJSON](t, mcpCall(t, e, readonlySession, "track_answer_form", mcpFormArgs(e, map[string]any{
		"form":    theirs.Ref,
		"answers": map[string]any{"rotated": map[string]any{"checked": true}},
		"submit":  true,
	})), "form")
	if done.Status != model.FormStatusSubmitted || done.SubmittedVia == nil || *done.SubmittedVia != "mcp" {
		t.Fatalf("read-only assignee's submit = %+v", done)
	}
	if got := decodeMCPField[formJSON](t, mcpCall(t, e, readonlySession, "track_reopen_form", mcpFormArgs(e, map[string]any{"form": theirs.Ref})), "form"); got.Status != model.FormStatusOpen {
		t.Fatalf("read-only assignee's reopen = %+v", got)
	}
	// The member who asked can't answer it for them.
	requireMCPErrorCode(t, mcpCallExpectError(t, e, session, "track_answer_form", mcpFormArgs(e, map[string]any{"form": theirs.Ref, "submit": true})), "forbidden")
}

// A connector answers for its user through MCP, where the form is marked as
// answered through MCP. REST goes on refusing it, so a form marked web or api
// was answered with the person's own session or API token.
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
	code, body := e.doWithToken(t, connector, http.MethodPost, e.formPath(form.Ref)+"/submit", nil)
	if code != http.StatusForbidden || !strings.Contains(string(body), "connected applications cannot answer forms") {
		t.Fatalf("connector REST submit code = %d body = %s, want 403", code, body)
	}

	submitted := decodeMCPField[formJSON](t, mcpCall(t, e.httpEnv, session, "track_answer_form", mcpFormArgs(e.httpEnv, map[string]any{
		"form":    form.Ref,
		"answers": map[string]any{"rotated": map[string]any{"checked": true}},
		"submit":  true,
	})), "form")
	if submitted.Status != model.FormStatusSubmitted || submitted.SubmittedVia == nil || *submitted.SubmittedVia != "mcp" {
		t.Fatalf("connector's submit = %+v, want submitted through mcp", submitted)
	}
	reopened := decodeMCPField[formJSON](t, mcpCall(t, e.httpEnv, session, "track_reopen_form", mcpFormArgs(e.httpEnv, map[string]any{"form": form.Ref})), "form")
	if reopened.Status != model.FormStatusOpen {
		t.Fatalf("connector's reopen = %+v", reopened)
	}

	// The person then submits with their own token, and the form says so.
	if got := e.mustSubmitForm(t, e.sessionToken, form.Ref); got.SubmittedVia == nil || *got.SubmittedVia != "api" {
		t.Fatalf("person's submit = %+v, want submitted through api", got)
	}
}
