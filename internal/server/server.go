package server

import (
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/bradleymackey/track-slash/internal/githubintegration"
	"github.com/bradleymackey/track-slash/internal/mailer"
	"github.com/bradleymackey/track-slash/internal/passkeys"
	"github.com/bradleymackey/track-slash/internal/realtime"
	objectstorage "github.com/bradleymackey/track-slash/internal/storage"
	"github.com/bradleymackey/track-slash/internal/store"
)

// corsAllowedMethods must cover every method the router answers. go-chi/cors
// aborts a preflight whose requested method is absent, which silently makes the
// route unreachable from any cross-origin browser client. HEAD is included even
// though no route registers it, because serveHEADAsGET answers it everywhere.
var corsAllowedMethods = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

type Server struct {
	store                *store.Store
	hub                  *realtime.Hub
	corsAllowedOrigins   []string
	apiWebSocketOrigins  realtime.OriginPolicy
	uiWebSocketOrigins   realtime.OriginPolicy
	devReload            bool
	objectStorage        *objectstorage.Service
	passkeys             *passkeys.Service
	publicOrigin         string
	csrfRandom           io.Reader
	secureCookies        bool
	httpsDeployment      bool
	sessionTTL           time.Duration
	authLimiter          *authRateLimiter
	trustedProxyCIDRs    []net.IPNet
	requestTimeout       time.Duration
	authRequestTimeout   time.Duration
	uploadTimeout        time.Duration
	downloadIdleTimeout  time.Duration
	formWaitMax          time.Duration
	formWaitPoll         time.Duration
	formWaits            *formWaitLimiter
	formMedia            FormMediaOptions
	previewTermsRequired bool
	webPushPublicKey     string
	apnsEnabled          bool
	appleAppIDs          []string
	githubIntegration    *githubintegration.Service
	// mailer is nil when email is off; see emailEnabled.
	mailer       mailer.Mailer
	emailLimiter *fixedWindowLimiter
	// background is work left running after a response, such as a password
	// reset email; see goBackground.
	background backgroundTasks
}

type Options struct {
	CORSAllowedOrigins  []string
	PublicOrigin        string
	SessionTTL          time.Duration
	AuthRateLimit       AuthRateLimitOptions
	TrustedProxyCIDRs   []net.IPNet
	RequestTimeout      time.Duration
	AuthRequestTimeout  time.Duration
	UploadTimeout       time.Duration
	DownloadIdleTimeout time.Duration
	// FormWait bounds waiting for a form to be answered: the longest one
	// request waits, how often it reads the form again, and how many requests
	// may wait at once on one form and in total. Zero values use the defaults.
	FormWait FormWaitOptions
	// FormMedia limits the files a form carries: the largest file, and how
	// long an upload URL works and how many files it takes. Zero values use
	// the defaults.
	FormMedia            FormMediaOptions
	PreviewTermsRequired bool
	DevReload            bool
	ObjectStorage        *objectstorage.Service
	WebPushPublicKey     string
	APNsEnabled          bool
	// AppleAppIDs are the iOS apps, as TEAMID.bundle-id, that may use this
	// site's passkeys. They are listed in apple-app-site-association.
	AppleAppIDs       []string
	GitHubIntegration *githubintegration.Service
	// Mailer turns email on. It is ignored without PublicOrigin, because every
	// link in a message is built from it, never from a request's Host.
	Mailer mailer.Mailer
}

type FormWaitOptions struct {
	Max     time.Duration
	Poll    time.Duration
	PerForm int
	Total   int
}

// New constructs a Server. corsAllowedOrigins is a list of exact browser
// origins allowed to use the cross-origin API. WebSocket browser origins are
// also constrained by PublicOrigin when using NewWithOptions.
func New(s *store.Store, hub *realtime.Hub, corsAllowedOrigins []string) *Server {
	return NewWithOptions(s, hub, Options{CORSAllowedOrigins: corsAllowedOrigins})
}

func NewWithOptions(s *store.Store, hub *realtime.Hub, opts Options) *Server {
	var passkeyService *passkeys.Service
	if s != nil {
		passkeyService = passkeys.New(s, opts.PublicOrigin)
	}
	publicOrigin, _ := url.Parse(opts.PublicOrigin)
	apiWebSocketOrigins, uiWebSocketOrigins := webSocketOriginPolicies(opts.PublicOrigin, opts.CORSAllowedOrigins)
	sessionTTL := opts.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = 7 * 24 * time.Hour
	}
	requestTimeout := opts.RequestTimeout
	if requestTimeout <= 0 {
		requestTimeout = 15 * time.Second
	}
	authRequestTimeout := opts.AuthRequestTimeout
	if authRequestTimeout <= 0 {
		authRequestTimeout = 30 * time.Second
	}
	uploadTimeout := opts.UploadTimeout
	if uploadTimeout <= 0 {
		uploadTimeout = 2 * time.Minute
	}
	downloadIdleTimeout := opts.DownloadIdleTimeout
	if downloadIdleTimeout <= 0 {
		downloadIdleTimeout = 30 * time.Second
	}
	formWaitMax := opts.FormWait.Max
	if formWaitMax <= 0 {
		formWaitMax = defaultFormWaitMax
	}
	formWaitPoll := opts.FormWait.Poll
	if formWaitPoll <= 0 {
		formWaitPoll = defaultFormWaitPoll
	}
	return &Server{
		store:                s,
		hub:                  hub,
		corsAllowedOrigins:   opts.CORSAllowedOrigins,
		apiWebSocketOrigins:  apiWebSocketOrigins,
		uiWebSocketOrigins:   uiWebSocketOrigins,
		devReload:            opts.DevReload,
		objectStorage:        opts.ObjectStorage,
		passkeys:             passkeyService,
		publicOrigin:         opts.PublicOrigin,
		csrfRandom:           rand.Reader,
		secureCookies:        publicOrigin != nil && publicOrigin.Scheme == "https",
		httpsDeployment:      publicOrigin != nil && publicOrigin.Scheme == "https",
		sessionTTL:           sessionTTL,
		authLimiter:          newAuthRateLimiter(opts.AuthRateLimit),
		trustedProxyCIDRs:    opts.TrustedProxyCIDRs,
		requestTimeout:       requestTimeout,
		authRequestTimeout:   authRequestTimeout,
		uploadTimeout:        uploadTimeout,
		downloadIdleTimeout:  downloadIdleTimeout,
		formWaitMax:          formWaitMax,
		formWaitPoll:         formWaitPoll,
		formWaits:            newFormWaitLimiter(opts.FormWait.PerForm, opts.FormWait.Total),
		formMedia:            opts.FormMedia.withDefaults(),
		previewTermsRequired: opts.PreviewTermsRequired,
		webPushPublicKey:     opts.WebPushPublicKey,
		apnsEnabled:          opts.APNsEnabled,
		appleAppIDs:          opts.AppleAppIDs,
		githubIntegration:    opts.GitHubIntegration,
		mailer:               emailMailer(opts),
		emailLimiter:         newEmailLimiter(),
	}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(newAccessLogger(os.Stdout))
	r.Use(middleware.Recoverer)
	r.Use(exposeRequestID)
	r.Use(s.securityHeaders)
	r.Use(s.requestDeadline)
	r.Use(limitRequestBody)
	if s.devReload {
		r.Use(s.devReloadMiddleware)
	}
	if len(s.corsAllowedOrigins) > 0 {
		// The OAuth discovery and token endpoints answer any origin and set
		// their own CORS headers, so they are routed around this middleware.
		// go-chi/cors answers a preflight from an origin outside the allow list
		// with a bare 200 and no headers, without calling the handler beneath,
		// which a browser reads as a refusal.
		r.Use(exceptOAuthPublicPaths(cors.Handler(cors.Options{
			AllowedOrigins:   s.corsAllowedOrigins,
			AllowedMethods:   corsAllowedMethods,
			AllowedHeaders:   []string{"Authorization", "Content-Type", "Accept", "If-Match", "Last-Event-ID", "MCP-Protocol-Version", "Mcp-Session-Id"},
			ExposedHeaders:   []string{"X-Request-ID", "Mcp-Session-Id"},
			AllowCredentials: false,
			MaxAge:           300,
		})))
	}

	r.Use(serveHEADAsGET)
	r.Use(redirectUITrailingSlash)

	// chi pushes these into any sub-router that has none of its own, so the
	// /api/v1 sub-router sets JSON responders explicitly to avoid answering
	// JSON clients with HTML.
	r.NotFound(s.uiOptionalAuth(s.uiNotFound))
	r.MethodNotAllowed(s.uiOptionalAuth(s.uiMethodNotAllowed))

	if s.devReload {
		r.Get(devReloadPath, s.devReloadEvents)
	}
	s.mountMCPRoutes(r)
	s.mountUIRoutes(r)

	r.Route("/api/v1", func(r chi.Router) {
		r.NotFound(apiNotFound)
		r.MethodNotAllowed(apiMethodNotAllowed)

		r.Get("/healthz", s.healthz)
		r.Post("/accounts", s.authIPRateLimited(s.createAccount))
		r.Post("/accounts/passkey/options", s.authIPRateLimited(s.createPasskeyAccountOptions))
		r.Post("/accounts/passkey", s.authIPRateLimited(s.createPasskeyAccount))
		r.Post("/session", s.authIPRateLimited(s.createSession))
		r.Post("/session/passkey/options", s.authIPRateLimited(s.createPasskeySessionOptions))
		r.Post("/session/passkey", s.authIPRateLimited(s.createPasskeySession))

		// A wait URL carries its own secret instead of an account's credentials,
		// and the request-deadline middleware gives it longer than other requests.
		r.Get("/form-waits/{waitKey}", s.getFormWait)
		// An upload URL carries its own secret too, and all it buys is putting
		// a file in its creator's pending uploads. It is registered beside the
		// wait URL because an agent's shell holds no account token either.
		r.Post("/form-uploads/{uploadKey}", s.uploadFormMediaWithKey)
		// A download URL carries its own secret as well, and all it buys is
		// reading the one file it was made for, for a few minutes.
		r.Get("/form-files/{fileKey}", s.getFormFileWithKey)

		// The request-deadline middleware exempts this long-lived connection.
		if s.hub != nil {
			r.Method(http.MethodGet, "/ws", s.authMiddleware(s.hub.Handler(s.apiWebSocketOrigins, s.authorizeTopic)))
		}

		r.Group(func(r chi.Router) {
			r.Use(s.authMiddleware)

			r.Get("/me", s.getMe)
			r.Get("/me/inbox", s.listInbox)
			r.Get("/search", s.search)
			r.Post("/me/profile-image", s.createMyProfileImage)
			r.Delete("/me/profile-image", s.deleteMyProfileImage)
			r.Patch("/me/settings", s.updateMySettings)
			// Sign-in methods are the account's credentials, so a connector can
			// neither see nor change them; see requireFirstPartyToken.
			r.Get("/me/password-login", firstPartyOnly(s.getMyPasswordLogin))
			r.Patch("/me/password-login", firstPartyOnly(s.updateMyPasswordLogin))
			r.Get("/me/passkeys", firstPartyOnly(s.listMyPasskeys))
			r.Post("/me/reauth/password", firstPartyOnly(s.authIPRateLimited(s.authAccountRateLimited(s.createPasswordReauth))))
			r.Post("/me/reauth/passkey/options", firstPartyOnly(s.authIPRateLimited(s.authAccountRateLimited(s.createPasskeyReauthOptions))))
			r.Post("/me/reauth/passkey", firstPartyOnly(s.authIPRateLimited(s.authAccountRateLimited(s.createPasskeyReauth))))
			r.Post("/me/passkeys/options", firstPartyOnly(s.createMyPasskeyOptions))
			r.Post("/me/passkeys", firstPartyOnly(s.createMyPasskey))
			r.Delete("/me/passkeys/{id}", firstPartyOnly(s.revokeMyPasskey))
			// A device receives the account's notifications for as long as it
			// stays registered, so a connector may not add or remove one.
			r.Put("/me/devices", firstPartyOnly(s.registerMyDevice))
			r.Delete("/me/devices", firstPartyOnly(s.unregisterMyDevice))
			r.Get("/me/tokens", s.listMyTokens)
			r.Post("/me/tokens", s.createMyToken)
			r.Delete("/me/tokens/{id}", s.revokeMyToken)
			r.Get("/me/oauth-grants", s.listMyOAuthGrants)
			r.Delete("/me/oauth-grants/{id}", s.disconnectMyOAuthGrant)
			r.Get("/me/github-tokens", s.listMyGitHubCredentials)
			r.Post("/me/github-tokens", s.createMyGitHubCredential)
			r.Patch("/me/github-tokens/{credentialID}", s.updateMyGitHubCredential)
			r.Delete("/me/github-tokens/{credentialID}", s.deleteMyGitHubCredential)
			r.Delete("/tokens/{id}", s.revokeToken)

			r.Route("/users", func(r chi.Router) {
				// Administering accounts is the site admin's own work, not a
				// connector's, even one an admin approved.
				r.Post("/", firstPartyOnly(s.createUser))
				r.Get("/", firstPartyOnly(s.listUsers))
				r.Get("/{id}/profile-image/content", s.getUserProfileImageContent)
				r.Get("/{id}/profile-image/thumbnail/content", s.getUserProfileImageThumbnailContent)
				r.Get("/{id}", firstPartyOnly(s.getUser))
				r.Delete("/{id}", firstPartyOnly(s.deleteUser))
				r.Post("/{id}/tokens", s.createUserToken)
				r.Get("/{id}/tokens", s.listUserTokens)
			})

			r.Route("/projects", func(r chi.Router) {
				r.Post("/", s.createProject)
				r.Get("/", s.listProjects)
			})

			r.Route("/{owner}", func(r chi.Router) {
				r.Route("/projects/{key}", func(r chi.Router) {
					r.Get("/", s.getProject)
					r.Get("/access", s.getProjectAccess)
					r.Patch("/access", s.updateProjectAccess)
					r.Patch("/sprint-mode", s.updateProjectSprintMode)
					r.Patch("/", s.updateProject)
					r.Delete("/", s.deleteProject)
					r.Post("/image", s.createProjectImage)
					r.Delete("/image", s.deleteProjectImage)
					r.Get("/image/content", s.getProjectImageContent)
					r.Get("/image/thumbnail/content", s.getProjectImageThumbnailContent)
					r.Put("/favorite", s.favoriteProject)
					r.Delete("/favorite", s.unfavoriteProject)
					r.Get("/changelog", s.listProjectChangelog)
					r.Get("/stats", s.getProjectStats)
					r.Get("/insights", s.getProjectInsights)
					r.Get("/timeline", s.getProjectTimeline)
					r.Get("/progress", s.getProjectProgress)
					r.Get("/search", s.searchProject)
					r.Get("/github/connections", s.listGitHubConnections)
					r.Post("/github/connections", s.connectGitHubRepository)
					r.Delete("/github/connections/{connectionID}", s.disconnectGitHubRepository)
					r.Get("/members/search", s.searchProjectMembers)
					r.Get("/members/candidates", s.searchAvailableProjectMembers)
					r.Get("/members", s.listProjectMembers)
					r.Get("/assignees", s.listProjectAssignees)
					r.Put("/members/{username}", s.grantProjectMember)
					r.Delete("/members/{username}", s.revokeProjectMember)
					r.Get("/blocks", s.listProjectBlocks)
					r.Put("/blocks/{username}", s.blockProjectUser)
					r.Delete("/blocks/{username}", s.unblockProjectUser)
					r.Post("/objects", s.createStorageObject)
					r.Get("/objects", s.listStorageObjects)
					r.Get("/objects/{objectRef}", s.getStorageObject)
					r.Get("/objects/{objectRef}/content", s.getStorageObjectContent)
					r.Delete("/objects/{objectRef}", s.deleteStorageObject)
					r.Post("/attachments", s.createProjectAttachment)
					r.Get("/attachments", s.listProjectAttachments)
					r.Get("/attachments/{objectRef}/content", s.getProjectAttachmentContent)
					r.Delete("/attachments/{objectRef}", s.deleteProjectAttachment)
					r.Post("/context-links", s.createIssueContextLinks)
					r.Post("/context", s.createProjectContext)
					r.Get("/context", s.listProjectContexts)
					r.Post("/context/{contextRef}/attachments", s.createContextAttachment)
					r.Get("/context/{contextRef}/attachments", s.listContextAttachments)
					r.Get("/context/{contextRef}/attachments/{objectRef}/content", s.getContextAttachmentContent)
					r.Delete("/context/{contextRef}/attachments/{objectRef}", s.deleteContextAttachment)
					r.Get("/context/{contextRef}", s.getProjectContext)
					r.Patch("/context/{contextRef}", s.updateProjectContext)
					r.Delete("/context/{contextRef}", s.deleteProjectContext)
					r.Post("/whiteboard", s.createWhiteboardPage)
					r.Get("/whiteboard", s.listWhiteboardPages)
					r.Get("/whiteboard/{pageRef}", s.getWhiteboardPage)
					r.Patch("/whiteboard/{pageRef}", s.updateWhiteboardPage)
					r.Delete("/whiteboard/{pageRef}", s.deleteWhiteboardPage)
					r.Post("/forms", s.createForm)
					r.Post("/forms/upload-urls", s.createFormUploadURL)
					r.Post("/forms/uploads", s.uploadFormMediaWithToken)
					r.Get("/forms", s.listForms)
					r.Get("/forms/{formRef}", s.getForm)
					r.Get("/forms/{formRef}/attachments/{objectRef}/content", s.getFormAttachmentContent)
					r.Post("/forms/{formRef}/attachments/{objectRef}/url", s.createFormFileURL)
					r.Post("/forms/{formRef}/answers/{questionID}/files", s.attachFormAnswerFile)
					r.Delete("/forms/{formRef}/answers/{questionID}/files/{objectRef}", s.removeFormAnswerFile)
					r.Put("/forms/{formRef}/answers", s.saveFormAnswers)
					r.Post("/forms/{formRef}/submit", s.submitForm)
					r.Post("/forms/{formRef}/reopen", s.reopenForm)
					r.Post("/forms/{formRef}/acknowledge", s.acknowledgeForm)
					r.Post("/forms/{formRef}/cancel", s.cancelForm)
					r.Post("/tags", s.createIssueTag)
					r.Get("/tags", s.listIssueTags)
					r.Get("/tags/{tagRef}", s.getIssueTag)
					r.Patch("/tags/{tagRef}", s.updateIssueTag)
					r.Delete("/tags/{tagRef}", s.deleteIssueTag)
					r.Post("/issues", s.createIssue)
					r.Get("/issues", s.listIssues)
					r.Get("/issues/deleted", s.listDeletedIssues)
					r.Patch("/sprints/planned-order", s.reorderPlannedSprints)
					r.Post("/sprints", s.createSprint)
					r.Get("/sprints", s.listProjectSprints)
					r.Get("/sprints/{sprintRef}", s.getSprint)
					r.Get("/sprints/{sprintRef}/history/issues", s.listSprintHistoryIssues)
					r.Patch("/sprints/{sprintRef}", s.updateSprint)
					r.Delete("/sprints/{sprintRef}", s.deleteSprint)
					r.Post("/sprints/{sprintRef}/complete", s.completeSprint)
					r.Post("/sprints/{sprintRef}/attachments", s.createSprintAttachment)
					r.Get("/sprints/{sprintRef}/attachments", s.listSprintAttachments)
					r.Get("/sprints/{sprintRef}/attachments/{objectRef}/content", s.getSprintAttachmentContent)
					r.Delete("/sprints/{sprintRef}/attachments/{objectRef}", s.deleteSprintAttachment)
					r.Get("/links/{linkRef}", s.getIssueLink)
					r.Patch("/links/{linkRef}", s.updateIssueLink)
					r.Delete("/links/{linkRef}", s.deleteIssueLink)
				})
				r.Route("/issues", func(r chi.Router) {
					r.Get("/", s.batchIssues)
					r.Get("/{issueRef}", s.getIssue)
					r.Patch("/{issueRef}", s.updateIssue)
					r.Delete("/{issueRef}", s.deleteIssue)
					r.Post("/{issueRef}/restore", s.restoreIssue)
					r.Post("/{issueRef}/sub-issues", s.createSubIssue)
					r.Get("/{issueRef}/sub-issues", s.listSubIssues)
					r.Post("/{issueRef}/comments", s.createComment)
					r.Get("/{issueRef}/comments", s.listComments)
					r.Get("/{issueRef}/comments/{commentRef}", s.getComment)
					r.Patch("/{issueRef}/comments/{commentRef}", s.updateComment)
					r.Delete("/{issueRef}/comments/{commentRef}", s.deleteComment)
					r.Post("/{issueRef}/attachments", s.createIssueAttachment)
					r.Get("/{issueRef}/attachments", s.listIssueAttachments)
					r.Get("/{issueRef}/attachments/{objectRef}/content", s.getIssueAttachmentContent)
					r.Delete("/{issueRef}/attachments/{objectRef}", s.deleteIssueAttachment)
					r.Post("/{issueRef}/context", s.createIssueContext)
					r.Get("/{issueRef}/context", s.listIssueContexts)
					r.Delete("/{issueRef}/context/{contextRef}", s.deleteIssueContextLink)
					r.Post("/{issueRef}/tags", s.attachIssueTag)
					r.Get("/{issueRef}/tags", s.listTagsForIssue)
					r.Delete("/{issueRef}/tags/{tagRef}", s.detachIssueTag)
					r.Post("/{issueRef}/links", s.createIssueLink)
					r.Get("/{issueRef}/links", s.listIssueLinks)
					r.Get("/{issueRef}/github-links", s.listGitHubIssueLinks)
					r.Post("/{issueRef}/github-links", s.createGitHubIssueLink)
					r.Delete("/{issueRef}/github-links/{githubLinkID}", s.deleteGitHubIssueLink)
					r.Post("/{issueRef}/github-links/{githubLinkID}/refresh", s.refreshGitHubIssueLink)
				})
			})
		})
	})

	return r
}

func webSocketOriginPolicies(publicOrigin string, corsAllowedOrigins []string) (realtime.OriginPolicy, realtime.OriginPolicy) {
	apiPolicy := realtime.OriginPolicy{AllowMissingOrigin: true}
	uiPolicy := realtime.OriginPolicy{}
	if publicOrigin == "" {
		apiPolicy.AllowLocalhostOrigins = true
		uiPolicy.AllowLocalhostOrigins = true
	} else {
		apiPolicy.AllowedOrigins = append(apiPolicy.AllowedOrigins, publicOrigin)
		uiPolicy.AllowedOrigins = append(uiPolicy.AllowedOrigins, publicOrigin)
	}
	for _, origin := range corsAllowedOrigins {
		if !containsOrigin(apiPolicy.AllowedOrigins, origin) {
			apiPolicy.AllowedOrigins = append(apiPolicy.AllowedOrigins, origin)
		}
	}
	return apiPolicy, uiPolicy
}

func containsOrigin(origins []string, candidate string) bool {
	for _, origin := range origins {
		if origin == candidate {
			return true
		}
	}
	return false
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "db unreachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// exposeRequestID copies chi's RequestID context value into the response so
// clients can quote it back in bug reports. Cheap and aids debugging.
func exposeRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := middleware.GetReqID(r.Context()); id != "" {
			w.Header().Set("X-Request-ID", id)
		}
		next.ServeHTTP(w, r)
	})
}
