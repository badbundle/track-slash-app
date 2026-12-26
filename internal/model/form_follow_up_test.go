package model

import (
	"net/url"
	"strings"
	"testing"
)

const testT3Path = "77e340f6-988a-4fce-9ceb-eaad8607de9f/mcp:8fd1bfed"

func TestT3ThreadAppURL(t *testing.T) {
	want := "t3code://threads/" + testT3Path
	for _, raw := range []string{
		"t3-thread://v2/" + testT3Path,
		"t3code://threads/" + testT3Path + "/",
		"https://app.t3.codes/threads/" + testT3Path + "?prompt=ignored",
	} {
		if got, ok := T3ThreadAppURL(raw); !ok || got != want {
			t.Errorf("T3ThreadAppURL(%q) = %q, %v, want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{
		"", "%zz", "https://example.com/threads/" + testT3Path, "https://app.t3.codes/" + testT3Path,
		"http://app.t3.codes/threads/" + testT3Path, "t3-thread://v1/" + testT3Path, "t3code://new/" + testT3Path,
		"t3code://threads/env", "t3code://threads/env/thread/more", "t3code://threads/../thread",
		"t3code://threads/env/a%20b", "https://user@app.t3.codes/threads/" + testT3Path, "javascript://threads/a/b",
	} {
		if got, ok := T3ThreadAppURL(raw); ok {
			t.Errorf("T3ThreadAppURL(%q) = %q, want it refused", raw, got)
		}
	}
}

func TestValidateFormDetailsKind(t *testing.T) {
	got, err := ValidateFormDetails(FormDetails{
		Title: "t", Kind: FormKindContinuation, ContinuationPrompt: "  Carry on.  ", OriginURL: "t3-thread://v2/" + testT3Path,
	})
	if err != nil || got.ContinuationPrompt != "Carry on." || got.OriginURL != "https://app.t3.codes/threads/"+testT3Path {
		t.Fatalf("continuation details = %+v, %v", got, err)
	}
	if _, err := ValidateFormDetails(FormDetails{Title: "t", Kind: FormKindAsync, OriginLabel: "Release"}); err != nil {
		t.Fatalf("async details: %v", err)
	}
	for _, tc := range []struct {
		name           string
		in             FormDetails
		field, message string
	}{
		{"unknown kind", FormDetails{Title: "t", Kind: "later"}, "kind", "continuation or async"},
		{"continuation without a prompt", FormDetails{Title: "t", Kind: FormKindContinuation, ContinuationPrompt: " "}, "continuation_prompt", "required"},
		{"async with a prompt", FormDetails{Title: "t", Kind: FormKindAsync, OriginLabel: "x", ContinuationPrompt: "p"}, "continuation_prompt", "only a continuation"},
		{"no kind with a prompt", FormDetails{Title: "t", ContinuationPrompt: "p"}, "continuation_prompt", "only a continuation"},
		// An emoji counts as two, as T3 Code counts it.
		{"long prompt", FormDetails{Title: "t", Kind: FormKindContinuation, ContinuationPrompt: strings.Repeat("🚀", FormMaxContinuationPromptLength/2+1)}, "continuation_prompt", "at most 4000"},
		{"async without a label", FormDetails{Title: "t", Kind: FormKindAsync}, "origin_label", "required for an async form"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateFormDetails(tc.in)
			wantFormError(t, err, tc.field, tc.message)
		})
	}
}

func TestFormFollowUp(t *testing.T) {
	const page = "https://trackslash.com/o/projects/KEY/forms/form-7"
	form := Form{
		Ref: "form-7", OwnerUsername: "o", ProjectKey: "KEY", Status: FormStatusSubmitted, Kind: FormKindContinuation,
		OriginLabel: "Release", OriginURL: "https://app.t3.codes/threads/" + testT3Path,
		ContinuationPrompt: "Ship a+b & c.\nThen stop.",
	}
	linkPrompt := func(raw, wantBase string) string {
		t.Helper()
		base, query, _ := strings.Cut(raw, "?")
		if base != wantBase || strings.Contains(query, "+") {
			t.Fatalf("link = %q, want base %q and no + in the query", raw, wantBase)
		}
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatalf("ParseQuery: %v", err)
		}
		return values.Get("prompt")
	}

	got := form.FollowUp(page)
	if got == nil || got.Kind != FormKindContinuation || linkPrompt(got.URL, "t3code://new") != got.Prompt {
		t.Fatalf("continuation = %+v", got)
	}
	for _, want := range []string{"catch-up skill", "override the skill", "form-7 in o/KEY", page, "track_acknowledge_form", "has stopped: Release https://app.t3.codes/", "\n\nShip a+b & c.\nThen stop."} {
		if !strings.Contains(got.Prompt, want) {
			t.Errorf("prompt misses %q: %s", want, got.Prompt)
		}
	}

	// T3 Code refuses a prompt over its limit, so the origin gives way.
	long := form
	long.OriginLabel = strings.Repeat("🚀", FormMaxOriginLabelLength)
	long.OriginURL = "https://example.com/" + strings.Repeat("🚀", 1900)
	long.ContinuationPrompt = strings.Repeat("a", FormMaxContinuationPromptLength)
	if got := long.FollowUp(page); utf16Length(got.Prompt) > t3PromptMaxLength || strings.Contains(got.Prompt, "has stopped") || !strings.HasSuffix(got.Prompt, long.ContinuationPrompt) {
		t.Fatalf("long prompt has %d units", utf16Length(got.Prompt))
	}
	bare := form
	bare.OriginLabel, bare.OriginURL = "", ""
	if got := bare.FollowUp(page); strings.Contains(got.Prompt, "has stopped") {
		t.Fatalf("prompt without an origin = %s", got.Prompt)
	}

	async := form
	async.Kind, async.ContinuationPrompt = FormKindAsync, ""
	if got := async.FollowUp(page); linkPrompt(got.URL, "t3code://threads/"+testT3Path) != got.Prompt || strings.Contains(got.Prompt, "catch-up") {
		t.Fatalf("async = %+v", got)
	}
	async.OriginURL = "https://example.com/session"
	if got := async.FollowUp(page); got == nil || got.URL != "" || got.Prompt == "" {
		t.Fatalf("async from elsewhere = %+v, want a message and no link", got)
	}

	none := form
	none.Kind = FormKindUnspecified
	if got := none.FollowUp(page); got != nil {
		t.Fatalf("no kind = %+v, want none", got)
	}
	for _, status := range []FormStatus{FormStatusOpen, FormStatusAcknowledged, FormStatusCancelled} {
		form.Status = status
		if got := form.FollowUp(page); got != nil {
			t.Fatalf("%s = %+v, want none", status, got)
		}
	}
}
