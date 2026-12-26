package server

import (
	"html/template"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
	"github.com/google/uuid"
)

type uiLoginData struct {
	Error     string
	Next      string
	CSRFToken string
	// Notice confirms something done before signing in, such as a password
	// reset. It opens the password form.
	Notice string
	// ForgotPassword links to the password reset form, which exists only
	// while email is on.
	ForgotPassword bool
}

type uiSignupData struct {
	Error                string
	Next                 string
	CSRFToken            string
	PreviewTermsRequired bool
}

type uiShellData struct {
	CSRFToken     string
	Authenticated bool
	Anonymous     bool
	User          model.User
	// Background is the signed-in user's backdrop preset. renderUIShell
	// loads it for a full page when it is left empty.
	Background        model.BackgroundPreset
	SidebarFavorites  uiSidebarFavoritesData
	SidebarRecents    uiSidebarRecentsData
	SidebarInbox      uiSidebarInboxData
	InboxPanel        *uiInboxPanelData
	SidebarActive     uiSidebarState
	WorkPanel         *uiWorkPanelData
	ProjectsPanel     *uiProjectsPanelData
	NewProjectPanel   *uiNewProjectPanelData
	NewIssuePanel     *uiNewIssuePanelData
	FormPanel         *uiFormPanelData
	HelpDeskPanel     *uiHelpDeskPanelData
	ProjectPanel      *uiProjectPanelData
	DeletedPanel      *uiDeletedIssuesPanelData
	DeletedIssuePanel *uiDeletedIssuePanelData
	IssuePanel        *uiIssuePanelData
	ContextManager    *uiContextManagerData
	TagManager        *uiTagManagerData
	TokenPanel        *uiTokenPanelData
	ProfilePanel      *uiProfilePanelData
	LoginPanel        *uiLoginPanelData
	NotificationPanel *uiNotificationPanelData
	EmailConfirmPanel *uiEmailConfirmPanelData
	SearchPanel       *uiSearchPanelData
	// Search is the search link beside the page title and in the phone app
	// bar. renderUIShell fills it from the page's project.
	Search     *uiSearchTriggerData
	ErrorPanel *uiErrorPanelData
}

type uiSidebarState struct {
	View      string
	ProjectID uuid.UUID
	// IssueID is set on issue pages. When the issue is listed in Recents, that
	// entry is the page's one active destination instead of its project.
	IssueID uuid.UUID
}

// uiSidebarRecentsData is the sidebar's Recents list: the issues the signed-in
// user opened most recently, newest first.
type uiSidebarRecentsData struct {
	Issues        []model.Issue
	ActiveIssueID uuid.UUID
	OOB           bool
}

// uiSidebarInboxData is the sidebar's Inbox link: how many forms are waiting on
// the signed-in user. Active marks the link on the Inbox page itself.
type uiSidebarInboxData struct {
	Count  int
	Active bool
	OOB    bool
}

type uiSidebarFavoritesData struct {
	Projects        []model.Project
	ActiveProjectID uuid.UUID
	OOB             bool
}

type uiUserAvatarData struct {
	ID           uuid.UUID
	Label        string
	Initials     string
	ThumbnailURL string
	Class        string
}

type uiProjectIconData struct {
	Label        string
	Initial      string
	ThumbnailURL string
	Class        string
}

type uiImagePickerData struct {
	CSRFToken    string
	Modal        uiModalData
	Label        string
	ThumbnailURL string
	Fallback     string
	Circular     bool
	TriggerLabel string
	UploadAction string
	DeleteAction string
	HasImage     bool
	HXTarget     string
}

type uiProjectFavoriteData struct {
	CSRFToken string
	Project   model.Project
	View      string
	Favorite  bool
	Sidebar   uiSidebarFavoritesData
}

type uiBreadcrumbData struct {
	Items []uiBreadcrumbItem
}

type uiBreadcrumbItem struct {
	Label    string
	Href     string
	HXGet    string
	IssueKey bool
	Current  bool
	// Plain is a crumb with nowhere to go yet: text, not a link.
	Plain bool
}

type uiIssueItem struct {
	Issue            model.Issue
	Project          model.Project
	Sprint           *model.Sprint
	Assignee         *model.ProjectAssignee
	SubIssueProgress store.SubIssueProgress
	// CompletedAt is set where a list shows when the issue was last completed
	// (moved to Done or Closed).
	CompletedAt *time.Time
	// SprintBadge is set where a list marks which sprint each issue is in:
	// the project All list in sprint mode. Views already grouped by sprint
	// leave it nil.
	SprintBadge *model.Sprint
}

// uiRangeOption is one choice in a range-control: a segmented set of links
// that reload the current project view over a different window of time.
type uiRangeOption struct {
	Label  string
	Href   string
	HXGet  string
	Active bool
}

type uiRangeControl struct {
	Label   string
	Options []uiRangeOption
}

func uiNewRangeControl(label string, options []uiRangeOption) uiRangeControl {
	return uiRangeControl{Label: label, Options: options}
}

type uiIssueColumn struct {
	Status model.Status
	Label  string
	Issues []uiIssueItem
}

type uiSprintDescriptionData struct {
	Project             model.Project
	Sprint              model.Sprint
	AttachmentCount     int
	DescriptionExpanded bool
	DescriptionHTML     template.HTML
	Attachments         []model.SprintAttachment
	AttachmentsHasMore  bool
}

type uiPlannedSprint struct {
	Project             model.Project
	Sprint              model.Sprint
	Issues              []uiIssueItem
	HasMore             bool
	IssueCounts         model.ProjectIssueStatusCounts
	AttachmentCount     int
	DescriptionExpanded bool
	DescriptionHTML     template.HTML
	Attachments         []model.SprintAttachment
	AttachmentsHasMore  bool
}

type uiSprintFormData struct {
	NameInput      string
	GoalInput      string
	StartDateInput string
	EndDateInput   string
	Error          string
}

type uiDescriptionAttachment struct {
	Object         model.StorageObject
	ContentHref    string
	InlineHref     string
	DeleteHref     string
	DeleteJSONHref string
	Markdown       string
	InlineImage    bool
}

type uiAttachmentListData struct {
	ID        string
	Items     []uiDescriptionAttachment
	HasMore   bool
	Editing   bool
	CanDelete bool
	UploadURL string
}

type uiDescriptionEditorData struct {
	Name        string
	Source      string
	Rows        int
	Autofocus   bool
	UploadURL   string
	ListTarget  string
	Placeholder string
}

type uiDescriptionBodyData struct {
	Source     string
	HTML       template.HTML
	EmptyLabel string
}

type uiSprintIssueFormData struct {
	IssueInput string
	Error      string
}

type uiAssigneeFilterItem struct {
	Assignee model.ProjectAssignee
	Selected bool
	Href     string
	HXGet    string
	HXPush   string
}

type uiTagFilterItem struct {
	Tag      model.IssueTag
	Label    string
	Selected bool
	Href     string
	HXGet    string
	HXPush   string
}

type uiProjectStatusFilterItem struct {
	Label  string
	Href   string
	HXGet  string
	HXPush string
	Active bool
}

type uiProjectPriorityFilterItem struct {
	Priority model.IssuePriority
	Label    string
	Href     string
	HXGet    string
	HXPush   string
	Active   bool
}

type uiProjectSortOptionItem struct {
	Label  string
	Icon   string
	Href   string
	HXGet  string
	HXPush string
	Active bool
}

type uiIssueControlsData struct {
	StatusFilters        []uiProjectStatusFilterItem
	PriorityFilters      []uiProjectPriorityFilterItem
	TagFilters           []uiTagFilterItem
	ActiveFilterCount    int
	SortOptions          []uiProjectSortOptionItem
	SortLabel            string
	DirectionOptions     []uiProjectSortOptionItem
	DirectionLabel       string
	DirectionIcon        string
	AssigneeFilters      []uiAssigneeFilterItem
	AssigneeFilterActive bool
	ClearAssigneeHref    string
	ClearAssigneeHXGet   string
	ClearAssigneeHXPush  string
}

type uiProjectAllIssuePageData struct {
	Issues    []uiIssueItem
	NextHXGet string
}

type uiIssueCommentItem struct {
	Comment                             model.Comment
	BodyHTML                            template.HTML
	AuthorID                            uuid.UUID
	AuthorUsername                      string
	AuthorName                          string
	AuthorProfileImageThumbnailObjectID *uuid.UUID
	CanEdit                             bool
	MembersOnly                         bool
}

type uiIssueLinkItem struct {
	Link        model.IssueLink
	LinkedIssue model.Issue
	HasIssue    bool
}

type uiProjectContextItem struct {
	Context             model.ProjectContextSummary
	LinkedIssues        []model.Issue
	LinkedIssuesHasMore bool
	LinkIssueInput      string
	LinkIssueError      string
}

type uiProjectContextOption struct {
	Value string
	Label string
}

type uiContextManagerItem struct {
	ID             uuid.UUID
	Ref            string
	Number         int
	Scope          model.ProjectContextScope
	Position       *int64
	Title          string
	ContentType    string
	SourceFilename *string
	UpdatedAt      time.Time
}

type uiContextManagerData struct {
	// permissions is the viewer's access to Project, kept so the project
	// header rendered around the manager matches every other project view.
	permissions store.ProjectPermissions

	CSRFToken          string
	Mode               string
	Action             string
	Project            model.Project
	Issue              model.Issue
	ParentIssue        *model.Issue
	HasIssue           bool
	CanWrite           bool
	OwnerCrumb         bool
	Items              []uiContextManagerItem
	HasMore            bool
	ContextOptions     []uiProjectContextOption
	ActiveContextID    uuid.UUID
	HasActiveContext   bool
	ActiveContext      model.ProjectContext
	ActiveHTML         template.HTML
	Attachments        []model.ContextAttachment
	AttachmentsHasMore bool
	LinkedIssues       []model.Issue
	LinkedIssueCount   int
	ContextInput       string
	ContextTitle       string
	ContextBody        string
	ContextError       string
	ContextCreateError string
	ContextUploadError string
	ContextEditTitle   string
	ContextEditBody    string
	ContextEditError   string
	LinkIssueInput     string
	LinkIssueError     string
}

type uiIssueSprintOption struct {
	Value string
	Label string
}

type uiAutocompleteOption struct {
	Value       string
	Label       string
	Badge       string
	SearchText  string
	TargetValue string
}

type uiOptionDropdownData struct {
	CSRFToken    string
	Action       string
	HXTarget     string
	HXPushURL    string
	CancelHXGet  string
	ToggleLabel  string
	ListLabel    string
	Name         string
	CurrentValue string
	CurrentLabel string
	CurrentIcon  string
	CurrentClass string
	Error        string
	Options      []uiOptionDropdownOption
}

type uiOptionDropdownOption struct {
	Value string
	Label string
	Icon  string
	Class string
}

type uiAutocompleteEditData struct {
	CSRFToken         string
	ID                string
	Label             string
	Action            string
	PanelPath         string
	IssueHref         string
	Name              string
	Value             string
	HiddenName        string
	HiddenValue       string
	TargetName        string
	Placeholder       string
	SaveLabel         string
	CancelLabel       string
	Error             string
	Autofocus         bool
	Collapsible       bool
	OptionsOpen       bool
	InputHXGet        string
	InputHXTrigger    string
	InputHXTarget     string
	InputHXSwap       string
	InputHXInclude    string
	InputHXPushURL    string
	SearchClearTarget string
	OptionsID         string
	EmptyLabel        string
	Options           []uiAutocompleteOption
}

type uiModalData struct {
	ID               string
	Title            string
	Description      string
	WidthClass       string
	CancelLabel      string
	CancelHXGet      string
	CancelHXPushURL  string
	Badges           []uiModalBadge
	ClientControlled bool
	Open             bool
}

type uiModalBadge struct {
	Label string
	Class string
}

type uiIssueDeleteNotice struct {
	CSRFToken string
	Issue     model.Issue
	CanWrite  bool
}

type uiTabBarData struct {
	Label string
	Items []uiTabItem
}

type uiTabItem struct {
	Label       string
	Icon        string
	Href        string
	HXGet       string
	HXTarget    string
	HXPushURL   string
	HXSelect    string
	HXSelectOOB string
	HXSwap      string
	Active      bool
	// MobileOverflow hides the tab below lg and WideOverflow below xl; the
	// owning page lists it in its overflow menu at those widths instead.
	MobileOverflow bool
	WideOverflow   bool
	// Count shows a count-badge after the label when it is above zero.
	Count int
}

type uiWorkPanelData struct {
	View           string
	Title          string
	Subtitle       string
	IssueListLabel string
	Issues         []uiIssueItem
	Columns        []uiIssueColumn
	HasMore        bool
	ProjectCount   int
	WorkTabs       uiTabBarData
	IssueControls  uiIssueControlsData
}

type uiProjectPanelData struct {
	CSRFToken                       string
	Project                         model.Project
	View                            string
	Anonymous                       bool
	CanWrite                        bool
	CanCreateIssues                 bool
	PublicIssueCreationEnabled      bool
	CanManageMembers                bool
	CanDeleteProject                bool
	DeleteProject                   bool
	DeleteProjectInput              string
	DeleteProjectError              string
	GitHubConfigured                bool
	GitHubConnections               []model.GitHubConnection
	GitHubCredentials               []model.GitHubCredential
	GitHubTokenLabels               map[uuid.UUID]string
	GitHubRepositoryInput           string
	GitHubCredentialInput           string
	GitHubTokenNameInput            string
	GitHubNewTokenOpen              bool
	GitHubConnectionError           string
	OwnerCrumb                      bool
	MembersPage                     bool
	Members                         []model.ProjectMember
	AccessSettings                  model.ProjectAccessSettings
	ViewerAccess                    uiProjectViewerAccess
	AccessError                     string
	SprintModeLocked                bool
	SprintModeError                 string
	BlockedUsers                    []model.ProjectUserBlock
	BlockInput                      string
	BlockError                      string
	MemberCandidates                []model.ProjectMemberCandidate
	MemberInput                     string
	MemberRoleInput                 model.ProjectMemberRole
	MemberError                     string
	Favorite                        bool
	ProjectTabs                     uiTabBarData
	EditProjectName                 bool
	ProjectNameInput                string
	ProjectNameError                string
	EditProjectDescription          bool
	ProjectDescriptionInput         string
	ProjectDescriptionError         string
	ProjectDescriptionHTML          template.HTML
	ProjectAttachments              []model.ProjectAttachment
	ProjectAttachmentsHasMore       bool
	AssigneeFilters                 []uiAssigneeFilterItem
	AssigneeFilterActive            bool
	ClearAssigneeHref               string
	ClearAssigneeHXGet              string
	ClearAssigneeHXPush             string
	ActiveSprint                    *model.Sprint
	LiveRefreshURL                  string
	ActiveSprintIssueCounts         model.ProjectIssueStatusCounts
	SprintProgress                  *uiSprintProgressData
	ActiveSprintDescription         uiSprintDescriptionData
	ActiveSprintAction              string
	ActiveSprintForm                uiSprintFormData
	ActiveSprintIssueForm           uiSprintIssueFormData
	SprintColumns                   []uiIssueColumn
	SprintControls                  uiIssueControlsData
	PlannedSprints                  []uiPlannedSprint
	NewSprint                       bool
	NewSprintForm                   uiSprintFormData
	PlannedSprintActionID           uuid.UUID
	PlannedSprintAction             string
	PlannedSprintForm               uiSprintFormData
	PlannedSprintIssueForm          uiSprintIssueFormData
	PlannedSprintAttachments        []model.SprintAttachment
	PlannedSprintAttachmentsHasMore bool
	AllIssues                       []uiIssueItem
	AllIssuePage                    uiProjectAllIssuePageData
	AllControls                     uiIssueControlsData
	SprintHistoryPage               uiProjectSprintHistoryPageData
	ChangelogPage                   uiProjectChangelogPageData
	ProjectStats                    model.ProjectStats
	Insights                        *uiProjectInsightsData
	InsightIssues                   *uiInsightIssuesData
	Timeline                        *uiProjectTimelineData
	Forms                           *uiProjectFormsData
	// CanReadMembersOnly shows the Forms menu item, which is the members'.
	CanReadMembersOnly  bool
	Progress            *uiProjectProgressData
	ProgressNotice      string
	Tags                []model.IssueTag
	ContextItems        []uiProjectContextItem
	ContextHasMore      bool
	ContextManager      *uiContextManagerData
	Whiteboard          *uiWhiteboardData
	DeleteNotice        *uiIssueDeleteNotice
	SprintIssuesHasMore bool
	PlannedHasMore      bool
}

const uiIssueListDefaultSort = store.ListIssuesSortUpdated
const uiProjectAllDefaultSort = uiIssueListDefaultSort

// uiOpenIssueStatuses is what a flat issue list shows when the URL asks for
// nothing: work that is still open. A list of everything ever filed is a
// worse answer to "what is on this project" than a list of what is left.
// Done and Cancelled stay one click away behind the Any filter.
func uiOpenIssueStatuses() []model.Status {
	return []model.Status{model.StatusTodo, model.StatusInProgress}
}

type uiIssueListQuery struct {
	Statuses []model.Status
	// AnyStatus is the URL explicitly asking for every status, which is not the
	// same as asking for nothing: nothing means the open-work default.
	AnyStatus   bool
	Priorities  []model.IssuePriority
	TagNames    []string
	Sort        store.ListIssuesSort
	Direction   store.ListIssuesSortDirection
	AssigneeIDs []uuid.UUID
	Cursor      string
}

type uiProjectAllQuery = uiIssueListQuery

type uiProjectSprintHistoryPageData struct {
	Project      model.Project
	Sprints      []model.Sprint
	Descriptions map[uuid.UUID]uiSprintDescriptionData
	StatusCounts map[uuid.UUID]model.ProjectIssueStatusCounts
	HasMore      bool
	NextCursor   string
}

type uiProjectSprintHistoryIssuePageData struct {
	Project   model.Project
	Sprint    model.Sprint
	Issues    []uiIssueItem
	NextHXGet string
}

type uiProjectChangelogPageData struct {
	Project    model.Project
	Entries    []model.ProjectChangelogEntry
	HasMore    bool
	NextCursor string
}

type uiDeletedIssuesPanelData struct {
	CSRFToken string
	Project   model.Project
	Issues    []model.Issue
	HasMore   bool
	CanWrite  bool
}

type uiDeletedIssuePanelData struct {
	CSRFToken string
	Issue     model.Issue
	Project   model.Project
	CanWrite  bool
	BackHref  string
	BackHXGet string
}

type uiIssuePanelData struct {
	CSRFToken          string
	Issue              model.Issue
	Project            model.Project
	CanWrite           bool
	GitHubConfigured   bool
	GitHubConnections  []model.GitHubConnection
	GitHubLinks        []uiGitHubIssueLink
	GitHubConnectionID string
	GitHubReference    string
	GitHubError        string
	OwnerCrumb         bool
	ParentIssue        *model.Issue
	Sprint             *model.Sprint
	Assignee           *model.User
	Reporter           *model.User
	EditTitle          bool
	EditDescription    bool
	EditStatus         bool
	PendingCloseReason bool
	EditCloseReason    bool
	EditPriority       bool
	EditWorker         bool
	EditDueDate        bool
	EditRepeat         bool
	RepeatFields       *uiRepeatFields
	EditAssignee       bool
	EditReporter       bool
	EditSprint         bool
	CanEditSprint      bool
	DescriptionHTML    template.HTML
	Attachments        []model.IssueAttachment
	AttachmentsHasMore bool
	TitleInput         string
	AssigneeInput      string
	ReporterInput      string
	SprintInput        string
	DueDateInput       string
	CloseReasonInput   string
	AssigneeError      string
	ReporterError      string
	SprintError        string
	TitleError         string
	DueDateError       string
	CloseReasonError   string
	MemberOptions      []model.User
	SprintOptions      []uiIssueSprintOption
	SubIssues          []model.Issue
	SubIssuesHasMore   bool
	AddSubIssue        bool
	SubIssueTitle      string
	SubIssueError      string
	Comments           []uiIssueCommentItem
	CommentsHasMore    bool
	CommentBody        string
	CommentError       string
	EditCommentID      uuid.UUID
	CommentEditBody    string
	CommentEditError   string
	// CommentVisibilityChoice offers the shared/members-only choice. It is
	// only worth asking where someone other than a member can read issues.
	CommentVisibilityChoice bool
	CommentVisibility       model.CommentVisibility
	CommentEditVisibility   model.CommentVisibility
	// HelpDesk names the reporter as the one a shared comment reaches.
	HelpDesk        bool
	Links           []uiIssueLinkItem
	LinksHasMore    bool
	AddLink         bool
	EditLinkID      uuid.UUID
	LinkTarget      string
	LinkRelation    string
	LinkError       string
	Contexts        []model.ProjectContext
	ContextsHasMore bool
	// IssueForms is set for members only, and only when the issue has forms.
	IssueForms        *uiIssueFormsData
	EditTags          bool
	TagModalAttached  []model.IssueTag
	TagModalAvailable []model.IssueTag
	TagInput          string
	TagError          string
	BackHref          string
	BackHXGet         string
	BackLabel         string
	DeleteNotice      *uiIssueDeleteNotice
	// SidebarRecents is set when an htmx navigation opens the issue. The panel
	// then also swaps the sidebar's Recents list out of band, because htmx
	// leaves the sidebar in place.
	SidebarRecents *uiSidebarRecentsData
}

// Live reports whether the issue page follows changes made elsewhere. It
// doesn't while a field, link, comment or tag list is open for editing, since
// a refresh would close it, or while a notice shows that a refresh would drop.
func (d *uiIssuePanelData) Live() bool {
	editing := d.EditTitle || d.EditDescription || d.EditStatus || d.PendingCloseReason ||
		d.EditCloseReason || d.EditPriority || d.EditWorker || d.EditDueDate || d.EditRepeat ||
		d.EditAssignee || d.EditReporter || d.EditSprint || d.EditTags || d.AddSubIssue ||
		d.AddLink || d.EditLinkID != uuid.Nil || d.EditCommentID != uuid.Nil
	return !editing && d.DeleteNotice == nil
}

type uiGitHubIssueLink struct {
	Link          model.GitHubIssueLink
	Stale         bool
	LastRefreshed uiLocalTimeData
}

type uiTagManagerData struct {
	CSRFToken   string
	Mode        string
	Project     model.Project
	Issue       model.Issue
	HasIssue    bool
	CanWrite    bool
	Tags        []model.IssueTag
	Available   []model.IssueTag
	BackHref    string
	BackHXGet   string
	BackLabel   string
	NameInput   string
	ColorInput  model.IssueTagColor
	TagError    string
	EditTagID   uuid.UUID
	EditName    string
	EditColor   model.IssueTagColor
	EditError   string
	AttachInput string
	AttachError string
}

type uiProjectsPanelData struct {
	Projects []model.Project
	HasMore  bool
	Owner    *model.User
	// Owners holds the public profile of every listed project's owner, keyed
	// by user ID, so each row can say whose project it is.
	Owners map[uuid.UUID]model.User
}

const uiProjectOwnerAvatarClass = "grid h-6 w-6 shrink-0 place-items-center border border-slate-300 bg-white text-[10px] font-semibold text-slate-700 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-200"

// OwnerAvatar is the avatar on the trailing edge of a project row. An owner
// missing from Owners falls back to the username the project already carries.
func (p *uiProjectsPanelData) OwnerAvatar(project model.Project) uiUserAvatarData {
	owner, ok := p.Owners[project.OwnerID]
	if !ok {
		return uiUserAvatarFields(project.OwnerID, "", project.OwnerUsername, "", nil, uiProjectOwnerAvatarClass)
	}
	return uiUserAvatarFields(owner.ID, owner.Name, owner.Username, "", owner.ProfileImageThumbnailObjectID, uiProjectOwnerAvatarClass)
}

type uiNewProjectPanelData struct {
	CSRFToken   string
	Error       string
	Key         string
	Name        string
	Description string
}

type uiNewIssuePanelData struct {
	CSRFToken         string
	Project           model.Project
	HasProject        bool
	ProjectScoped     bool
	PublicSubmission  bool
	ProjectID         string
	ProjectInput      string
	ProjectSearchOpen bool
	ProjectOptions    []model.Project
	Error             string
	Title             string
	Description       string
	Priority          string
	Worker            string
	Private           bool
	DueDate           string
	Repeat            uiRepeatFields
	AssigneeInput     string
	ReporterInput     string
	MemberOptions     []model.User
	BackHref          string
	BackHXGet         string
}

type uiTokenPanelData struct {
	CSRFToken string
	// Tokens holds API tokens only. Web sessions are numerous, short-lived, and
	// their names carry no information, so listing them one by one buried the
	// tokens people actually manage.
	Tokens         []model.AuthToken
	ActiveSessions int
	Error          string
	Created        string
	// ConnectedApps counts live access tokens issued to OAuth clients. They are
	// minted and retired on their own schedule as connectors refresh, so a row
	// each would churn beneath the tokens people actually manage.
	ConnectedApps int
	// OAuthGrants are the connectors this user approved, whoever registered
	// them, each of which they can disconnect.
	OAuthGrants         []model.OAuthGrant
	OAuthClients        []model.OAuthClient
	OAuthError          string
	CreatedClientID     string
	CreatedClientSecret string
	GitHubConfigured    bool
	GitHubTokens        []model.GitHubCredential
	// GitHubTokenFormFor names the form a GitHub token error belongs to: "new"
	// for the add form, or a saved token's ID for its edit form.
	GitHubTokenFormFor   string
	GitHubTokenError     string
	GitHubTokenNameInput string
	GitHubTokenSaved     string
}

// uiOAuthConsentData backs the screen that asks a user to approve a connector.
// It is rendered standalone rather than inside the app shell: this is an
// interstitial shown on behalf of a third party, not a page of the product.
type uiOAuthConsentData struct {
	CSRFToken  string
	User       model.User
	ClientName string
	// RegisteredBy is who registered the client. Anyone can register one
	// and name it anything, so the page says whose it is.
	RegisteredBy  string
	ClientID      string
	RedirectURI   string
	RedirectHost  string
	State         string
	Scope         string
	Resource      string
	CodeChallenge string
}

type uiOAuthErrorData struct {
	Title   string
	Message string
}

// uiAccountPage is one of the signed-in user's own account pages. The sidebar's
// account group and the account menu both render from uiAccountPages, so the
// two cannot drift apart.
type uiAccountPage struct {
	View  string
	Label string
	Path  string
	Icon  string
}

// uiProfilePanelData backs the Profile account page: profile image, display
// name, and email.
type uiProfilePanelData struct {
	CSRFToken       string
	User            model.User
	ProfileError    string
	ProfileSaved    bool
	Background      model.BackgroundPreset
	BackgroundError string
	BackgroundSaved bool
	// BackdropOOB adds the saved backdrop to an htmx response, which replaces
	// only #main.
	BackdropOOB bool
	// Email is the Email card, set only while email is on. The address is then
	// changed there, through a confirmed link, instead of in the profile form.
	Email *uiEmailPanelData
}

// uiLoginPanelData backs the Login account page: passkeys and password. They
// must share a page: the password login toggle reauthenticates through the
// passkeys panel, and changing a passkey can ask for the current password.
type uiLoginPanelData struct {
	CSRFToken       string
	PasswordError   string
	PasswordChanged bool
	PasswordLogin   model.PasswordLoginState
	Passkeys        []model.PasskeyCredential
}

// uiNotificationPanelData backs the Notifications account page: browser push
// subscription and notification categories.
type uiNotificationPanelData struct {
	CSRFToken       string
	PushEnabled     bool
	PushPublicKey   string
	PushPreferences model.PushNotificationPreferences
	PushDeviceCount int
}

// uiHelpDeskPanelData is a help-desk reporter's view of a project: the form to
// file an issue, the list of issues they filed, or one of those issues. It
// carries nothing the reporter may not see.
type uiHelpDeskPanelData struct {
	CSRFToken string
	// View is "new", "issues" or "issue".
	View    string
	Project model.Project

	Title       string
	Description string
	Private     bool
	Error       string

	// PublicProject is set when the reporter can also read the project: the
	// non-member reporter of a private issue on a public project. Their page
	// links back to the project rather than to a help desk's list.
	PublicProject   bool
	CanCreateIssues bool

	Issues        []model.ReporterIssue
	IssuesHasMore bool

	Issue            model.ReporterIssue
	DescriptionHTML  template.HTML
	Comments         []uiHelpDeskComment
	CommentsHasMore  bool
	CommentBody      string
	CommentError     string
	EditCommentID    uuid.UUID
	CommentEditBody  string
	CommentEditError string
}

// uiHelpDeskComment is a shared comment as a reporter sees it: the author's
// display name, never their email.
type uiHelpDeskComment struct {
	Comment                             model.Comment
	BodyHTML                            template.HTML
	AuthorID                            uuid.UUID
	AuthorName                          string
	AuthorProfileImageThumbnailObjectID *uuid.UUID
	FromReporter                        bool
}
