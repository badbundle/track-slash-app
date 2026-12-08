package server_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/server"
)

func TestUIPushNotificationSettingsAndBrowserSubscription(t *testing.T) {
	t.Parallel()
	publicKey := base64.RawURLEncoding.EncodeToString(make([]byte, 65))
	e := newHTTPEnvWithOptions(t, server.Options{WebPushPublicKey: publicKey})
	user, token := e.mustUserToken(t, "ui-push-settings")
	body := e.uiGet(t, "/settings/notifications", token)
	for _, want := range []string{
		"Browser notifications", "Enable on this browser", "Notification categories", "Mentions",
		"New assignments", "Forms", "A form is waiting on your answers.", "Relevant comments", "Status changes", "Due-date changes",
		`data-push-enabled="true"`, `data-push-public-key="` + publicKey + `"`, "0 browsers",
		`name="mentions"`, `name="assignments"`, `name="forms"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("push settings missing %q: %s", want, body)
		}
	}
	if !strings.Contains(body, `name="mentions" class="mt-1 h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500" checked`) ||
		!strings.Contains(body, `name="assignments" class="mt-1 h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500" checked`) ||
		!strings.Contains(body, `name="forms" class="mt-1 h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500" checked`) ||
		strings.Contains(body, `name="comments" class="mt-1 h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500" checked`) {
		t.Fatalf("push preference defaults incorrect: %s", body)
	}

	form := url.Values{"comments": {"on"}, "status_changes": {"on"}, "due_date_changes": {"on"}}
	res := e.uiDoNoRedirect(t, http.MethodPost, "/settings/push/preferences", token, strings.NewReader(form.Encode()))
	defer res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/settings/notifications" {
		t.Fatalf("preference update code=%d location=%q body=%s", res.StatusCode, res.Header.Get("Location"), readBody(t, res))
	}
	preferences, err := e.store.GetPushNotificationPreferences(e.ctx, user.ID)
	wantPreferences := model.PushNotificationPreferences{Comments: true, StatusChanges: true, DueDateChanges: true}
	if err != nil || preferences != wantPreferences {
		t.Fatalf("updated preferences = %+v, %v", preferences, err)
	}

	// The Forms row round-trips: on after being ticked, and off when left out.
	res = e.uiDoNoRedirect(t, http.MethodPost, "/settings/push/preferences", token, strings.NewReader(url.Values{"forms": {"on"}}.Encode()))
	res.Body.Close()
	if preferences, err := e.store.GetPushNotificationPreferences(e.ctx, user.ID); err != nil || preferences != (model.PushNotificationPreferences{Forms: true}) {
		t.Fatalf("forms-only preferences = %+v, %v", preferences, err)
	}
	if body := e.uiGet(t, "/settings/notifications", token); !strings.Contains(body, `name="forms" class="mt-1 h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500" checked`) {
		t.Fatalf("forms row not ticked after saving: %s", body)
	}

	endpoint := "https://push.example.test/browser"
	request := map[string]any{
		"endpoint": endpoint,
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(make([]byte, 65)),
			"auth":   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		},
	}
	request["endpoint"] = "https://127.0.0.1:8443/push"
	requestBody, _ := json.Marshal(request)
	res = e.uiDoNoRedirectWithHeaders(t, http.MethodPost, "/settings/push/subscription", token, strings.NewReader(string(requestBody)), map[string]string{"Content-Type": "application/json"})
	defer res.Body.Close()
	if body := readBody(t, res); res.StatusCode != http.StatusConflict || !strings.Contains(body, "public address") {
		t.Fatalf("loopback subscription code=%d body=%s", res.StatusCode, body)
	}
	request["endpoint"] = endpoint
	requestBody, _ = json.Marshal(request)
	res = e.uiDoNoRedirectWithHeaders(t, http.MethodPost, "/settings/push/subscription", token, strings.NewReader(string(requestBody)), map[string]string{
		"Content-Type": "application/json", "User-Agent": "Push Browser",
	})
	defer res.Body.Close()
	if body := readBody(t, res); res.StatusCode != http.StatusCreated || !strings.Contains(body, `"subscribed":true`) {
		t.Fatalf("subscription create code=%d body=%s", res.StatusCode, body)
	}
	stateBody := e.uiPushSubscriptionState(t, token, endpoint)
	if !strings.Contains(stateBody, `"subscribed":true`) {
		t.Fatalf("subscription state = %s", stateBody)
	}
	if body := e.uiGet(t, "/settings/notifications", token); !strings.Contains(body, "1 browser") {
		t.Fatalf("notifications page missing browser count: %s", body)
	}

	deleteBody, _ := json.Marshal(map[string]string{"endpoint": endpoint})
	res = e.uiDoNoRedirectWithHeaders(t, http.MethodDelete, "/settings/push/subscription", token, strings.NewReader(string(deleteBody)), map[string]string{"Content-Type": "application/json"})
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("subscription delete code=%d body=%s", res.StatusCode, readBody(t, res))
	}
	stateBody = e.uiPushSubscriptionState(t, token, endpoint)
	if !strings.Contains(stateBody, `"subscribed":false`) {
		t.Fatalf("disabled subscription state = %s", stateBody)
	}
}

func TestUIPushNotificationValidationConfigurationAndServiceWorker(t *testing.T) {
	t.Parallel()
	e := newHTTPEnv(t)
	_, token := e.mustUserToken(t, "ui-push-validation")
	body := e.uiGet(t, "/settings/notifications", token)
	if !strings.Contains(body, "Browser push is not configured on this deployment.") || !strings.Contains(body, `data-push-enabled="false"`) {
		t.Fatalf("disabled push settings = %s", body)
	}

	res := e.uiDoNoRedirect(t, http.MethodPost, "/settings/push/preferences", token, strings.NewReader("mentions=%zz"))
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed preferences code=%d body=%s", res.StatusCode, readBody(t, res))
	}

	res = e.uiDoNoRedirectWithHeaders(t, http.MethodPost, "/settings/push/subscription", token, strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json"})
	defer res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("disabled subscription code=%d body=%s", res.StatusCode, readBody(t, res))
	}
	res = e.uiDoNoRedirect(t, http.MethodGet, "/settings/push/subscription", token, nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing endpoint state code=%d body=%s", res.StatusCode, readBody(t, res))
	}
	// The endpoint is a capability URL, so it is not read from a query string,
	// where access logs would record it.
	res = e.uiDoNoRedirect(t, http.MethodGet, "/settings/push/subscription?endpoint="+url.QueryEscape("https://push.example.test/x"), token, nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("query endpoint state code=%d body=%s", res.StatusCode, readBody(t, res))
	}
	res = e.uiDoNoRedirectWithHeaders(t, http.MethodDelete, "/settings/push/subscription", token, strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json"})
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing endpoint delete code=%d body=%s", res.StatusCode, readBody(t, res))
	}

	res = e.uiDoNoRedirect(t, http.MethodGet, "/service-worker.js", "", nil)
	defer res.Body.Close()
	workerBody := readBody(t, res)
	if res.StatusCode != http.StatusOK || res.Header.Get("Service-Worker-Allowed") != "/" ||
		!strings.Contains(res.Header.Get("Content-Type"), "text/javascript") ||
		!strings.Contains(workerBody, `addEventListener("push"`) || !strings.Contains(workerBody, `addEventListener("notificationclick"`) {
		t.Fatalf("service worker code=%d headers=%v body=%s", res.StatusCode, res.Header, workerBody)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "worker-src 'self'") {
		t.Fatalf("service worker CSP = %q", res.Header.Get("Content-Security-Policy"))
	}
}

func (e *httpEnv) uiPushSubscriptionState(t *testing.T, token, endpoint string) string {
	t.Helper()
	res := e.uiDoNoRedirectWithHeaders(t, http.MethodGet, "/settings/push/subscription", token, nil, map[string]string{"X-Push-Endpoint": endpoint})
	defer res.Body.Close()
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("push subscription state code=%d body=%s", res.StatusCode, body)
	}
	return body
}
