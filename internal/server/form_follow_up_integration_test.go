package server_test

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

const testT3Thread = "77e340f6-988a-4fce/8fd1bfed-8f68"

type followUpFormJSON struct {
	formJSON
	Kind               model.FormKind      `json:"kind"`
	ContinuationPrompt string              `json:"continuation_prompt"`
	FollowUp           *model.FormFollowUp `json:"follow_up"`
}

var followUpLink = regexp.MustCompile(`href="([^"]*)" data-form-follow-up-link`)

// A continuation form says its thread has stopped, and offers a new thread
// from the submit until the answers are picked up.
func TestUIFormContinuationFollowUp(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	assignee, token := e.mustProjectMemberToken(t, "follow-up-assignee")
	_, otherToken := e.mustProjectMemberToken(t, "follow-up-other")
	form := e.mustUIForm(t, assignee.ID, func(p *store.CreateFormParams) {
		p.Definition.Sections[0].Questions[3].Default = &model.FormValue{Text: "Because"}
		p.OriginURL = "t3-thread://v2/" + testT3Thread
		p.Kind = model.FormKindContinuation
		p.ContinuationPrompt = `Ship <b>it</b> & "stop".`
	})
	path := e.uiFormPath(form)

	_, body := e.uiFormGetDoc(t, path, token)
	requireContains(t, "open page", body, `data-form-kind="continuation"`, `href="t3code://threads/`+testT3Thread+`"`)
	requireOmits(t, "open page", body, "data-form-follow-up", "ZgotmplZ", "Ship &lt;b&gt;")

	res, body := e.uiFormPost(t, path+"/submit", token, nil, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("submit code = %d body = %s", res.StatusCode, body)
	}
	requireContains(t, "submitted panel", body, `data-form-follow-up="continuation"`, "Continue in T3 Code", "Copy prompt", "Ship &lt;b&gt;it&lt;/b&gt;")
	requireOmits(t, "submitted panel", body, "data-form-kind", "ZgotmplZ", "Ship <b>")
	link := followUpLink.FindStringSubmatch(body)
	if link == nil || !strings.HasPrefix(html.UnescapeString(link[1]), "t3code://new?prompt=Catch%20up") {
		t.Fatalf("follow-up link = %v", link)
	}

	// The person whose thread asked sees it too, and no other member does.
	_, body = e.uiFormGetDoc(t, path, e.authToken)
	requireContains(t, "creator's page", body, `data-form-follow-up="continuation"`)
	_, body = e.uiFormGetDoc(t, path, otherToken)
	requireOmits(t, "another member's page", body, "data-form-follow-up")

	if _, err := e.store.AcknowledgeForm(e.ctx, form.ID); err != nil {
		t.Fatalf("AcknowledgeForm: %v", err)
	}
	_, body = e.uiFormGetDoc(t, path, token)
	requireOmits(t, "picked up page", body, "data-form-follow-up")
}

func TestUIFormAsyncFollowUp(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	for _, tc := range []struct {
		name, origin string
		link         bool
	}{
		{"a T3 Code thread", "https://app.t3.codes/threads/" + testT3Thread, true},
		{"a thread elsewhere", "https://chat.example.com/thread/42", false},
	} {
		form := e.mustUIForm(t, e.adminID, func(p *store.CreateFormParams) {
			p.Definition.Sections[0].Questions[3].Default = &model.FormValue{Text: "Because"}
			p.OriginURL = tc.origin
			p.Kind = model.FormKindAsync
		})
		_, body := e.uiFormGetDoc(t, e.uiFormPath(form), e.authToken)
		requireContains(t, tc.name+" open", body, `data-form-kind="async"`, "Thread still working")
		_, body = e.uiFormPost(t, e.uiFormPath(form)+"/submit", e.authToken, nil, false)
		requireContains(t, tc.name, body, `data-form-follow-up="async"`, "Copy message", form.Ref+" in ")
		link := followUpLink.FindStringSubmatch(body)
		if (link != nil) != tc.link {
			t.Fatalf("%s: link = %v, want one: %v", tc.name, link, tc.link)
		}
		if tc.link && !strings.HasPrefix(html.UnescapeString(link[1]), "t3code://threads/"+testT3Thread+"?prompt=Trackslash%20") {
			t.Fatalf("%s: link = %q", tc.name, link[1])
		}
	}
}

func TestHTTPFormKinds(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	created := e.mustCreateForm(t, map[string]any{
		"kind": "continuation", "continuation_prompt": " Carry on. ", "origin_url": "t3-thread://v2/" + testT3Thread,
	})
	if created.OriginURL != "https://app.t3.codes/threads/"+testT3Thread {
		t.Fatalf("origin_url = %q, want the https link to the thread", created.OriginURL)
	}
	_, body := e.do(t, http.MethodGet, e.formPath(created.Ref), nil)
	if got := decode[followUpFormJSON](t, body); got.Kind != model.FormKindContinuation || got.ContinuationPrompt != "Carry on." || got.FollowUp != nil {
		t.Fatalf("open form = %+v, want its kind and prompt and no follow-up", got)
	}
	e.mustSubmitForm(t, e.authToken, created.Ref)
	_, body = e.do(t, http.MethodGet, e.formPath(created.Ref), nil)
	if got := decode[followUpFormJSON](t, body); got.FollowUp == nil || !strings.HasSuffix(got.FollowUp.Prompt, "\n\nCarry on.") || !strings.HasPrefix(got.FollowUp.URL, "t3code://new?prompt=") {
		t.Fatalf("submitted form follow-up = %+v", got.FollowUp)
	}
}

func TestMCPFormKinds(t *testing.T) {
	t.Parallel()
	e := newMCPHTTPEnv(t, nil)
	session := mcpConnect(t, e, e.authToken)
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"owner": e.ownerUsername, "key": e.projKey, "title": "Ask", "sections": formTestSections()}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	res, err := session.CallTool(e.ctx, &mcp.CallToolParams{Name: "track_create_form", Arguments: args(map[string]any{
		"kind": "continuation", "continuation_prompt": "Carry on.", "origin_url": "t3-thread://v2/" + testT3Thread,
	})})
	if err != nil || res.IsError {
		t.Fatalf("create a continuation form = %+v, %v", res, err)
	}
	form, err := e.store.GetFormByProjectNumber(e.ctx, e.projectID, 1)
	if err != nil || form.Kind != model.FormKindContinuation || form.ContinuationPrompt != "Carry on." {
		t.Fatalf("form = %+v, %v", form, err)
	}
	for _, bad := range []map[string]any{{"kind": "later"}, {"kind": "continuation"}, {"kind": "async"}} {
		if res, err := session.CallTool(e.ctx, &mcp.CallToolParams{Name: "track_create_form", Arguments: args(bad)}); err == nil && !res.IsError {
			t.Fatalf("create with %v was accepted", bad)
		}
	}
}
