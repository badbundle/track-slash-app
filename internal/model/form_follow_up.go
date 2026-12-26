package model

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
)

// FormKind says what the thread that asked a form does while it waits, which
// decides where the person goes once they have answered.
type FormKind string

const (
	// FormKindUnspecified is a form that doesn't say, such as one from before
	// forms had kinds.
	FormKindUnspecified FormKind = ""
	// FormKindContinuation is a form whose thread needs the answers before it
	// can go on, and has stopped. A new thread carries on from the form's
	// continuation prompt.
	FormKindContinuation FormKind = "continuation"
	// FormKindAsync is a form whose thread is still working, and is told when
	// the form is answered.
	FormKindAsync FormKind = "async"
)

func (k FormKind) Valid() bool {
	return k == FormKindUnspecified || k == FormKindContinuation || k == FormKindAsync
}

// FormMaxContinuationPromptLength leaves room, within the 8000 characters T3
// Code takes from a link, for what FollowUp puts around the prompt.
const FormMaxContinuationPromptLength = 4000

// t3PromptMaxLength is the longest prompt T3 Code opens from a link, in
// UTF-16 units. It refuses the link of a longer one.
const t3PromptMaxLength = 8000

const t3WebHost = "app.t3.codes"

var t3IDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)

// t3Thread names a thread in T3 Code.
type t3Thread struct{ environment, thread string }

func (t t3Thread) webURL() string { return "https://" + t3WebHost + "/threads/" + t.path() }
func (t t3Thread) appURL() string { return "t3code://threads/" + t.path() }
func (t t3Thread) path() string   { return t.environment + "/" + t.thread }

// parseT3Thread reads a link to a T3 Code thread in any of the forms T3 Code
// gives out: t3-thread://v2/ENV/THREAD, which its tools return for a thread,
// t3code://threads/ENV/THREAD and https://app.t3.codes/threads/ENV/THREAD.
func parseT3Thread(raw string) (t3Thread, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return t3Thread{}, false
	}
	path := strings.TrimPrefix(u.Path, "/")
	switch {
	case u.Scheme == "t3-thread" && u.Host == "v2", u.Scheme == "t3code" && u.Host == "threads":
	case u.Scheme == "https" && u.Host == t3WebHost && strings.HasPrefix(path, "threads/"):
		path = strings.TrimPrefix(path, "threads/")
	default:
		return t3Thread{}, false
	}
	environment, thread, _ := strings.Cut(strings.TrimSuffix(path, "/"), "/")
	if !t3IDPattern.MatchString(environment) || !t3IDPattern.MatchString(thread) {
		return t3Thread{}, false
	}
	return t3Thread{environment: environment, thread: thread}, true
}

// T3ThreadAppURL is the link that opens a T3 Code thread in the T3 Code app,
// or false when raw is not a link to one.
func T3ThreadAppURL(raw string) (string, bool) {
	thread, ok := parseT3Thread(raw)
	if !ok {
		return "", false
	}
	return thread.appURL(), true
}

// FormFollowUp is what the person does once a form is answered.
type FormFollowUp struct {
	Kind FormKind `json:"kind"`
	// Prompt is the message for the new thread, or for the one that asked.
	Prompt string `json:"prompt"`
	// URL opens T3 Code with Prompt written and not sent. It is empty for an
	// async form whose origin is not a T3 Code thread.
	URL string `json:"url"`
}

// FollowUp is the next step for an answered form of a known kind. There is
// none before the form is submitted, and none after it is picked up, when a
// thread already has the answers. FormURL is the form's page.
func (f Form) FollowUp(formURL string) *FormFollowUp {
	if f.Status != FormStatusSubmitted {
		return nil
	}
	read := fmt.Sprintf("Trackslash %s in %s/%s is answered: %s\nRead the answers with track_get_form, act on them, then call track_acknowledge_form.",
		f.Ref, f.OwnerUsername, f.ProjectKey, formURL)
	switch f.Kind {
	case FormKindContinuation:
		origin := strings.TrimSpace(f.OriginLabel + " " + f.OriginURL)
		if origin != "" {
			origin = "\nThe thread that asked has stopped: " + origin
		}
		build := func(origin string) string {
			return "Catch up on this work with the catch-up skill, if you have it, then carry on from the answers. " +
				"The answers and the notes below override the skill: if they say to change nothing, change nothing.\n\n" +
				read + origin + "\n\n" + f.ContinuationPrompt
		}
		prompt := build(origin)
		if utf16Length(prompt) > t3PromptMaxLength {
			prompt = build("") // a very long origin URL; the form's page has it too
		}
		return &FormFollowUp{Kind: f.Kind, Prompt: prompt, URL: "t3code://new?prompt=" + escapePrompt(prompt)}
	case FormKindAsync:
		out := &FormFollowUp{Kind: f.Kind, Prompt: read}
		if thread, ok := parseT3Thread(f.OriginURL); ok {
			out.URL = thread.appURL() + "?prompt=" + escapePrompt(read)
		}
		return out
	}
	return nil
}

func utf16Length(s string) int { return len(utf16.Encode([]rune(s))) }

// escapePrompt escapes a query value with %20 for a space, which every reader
// understands, where some take + literally.
func escapePrompt(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
