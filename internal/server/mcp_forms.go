package server

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
)

// mcpCreateFormDescription teaches the convention as well as the tool, because
// a tool description is how an agent learns when to reach for a form.
const mcpCreateFormDescription = "Ask a person for decisions through a form they answer in the browser. " +
	"Use it when work is blocked on a person's choices or on something only they can do: put every open question in one form, and first do the work that doesn't depend on the answers. " +
	"Always set kind, which decides where the person goes once they have answered. " +
	"Use continuation when nothing is left to do without the answers: put everything a new thread needs in continuation_prompt, give the person the url, then end your turn without waiting, and settle or close your own thread if you have a tool for it. The person starts a new thread from the form, and that thread reads the answers. " +
	"Write continuation_prompt for an agent that has seen none of this conversation: the goal, what is done, the working folder as an absolute path, branches, pull requests and issues, what each answer decides, and the next step. The form's link and the steps to read and acknowledge it are added for you, so leave them out. " +
	"Use async when you go on working: the form links back to your thread, so the person can tell it the form is answered. " +
	"Give each question a default with the answer you suggest, so the person only has to confirm it. " +
	"Name the thread or session that is asking in origin_label, and set origin_url when it has a link, so the person knows where to return. In T3 Code, origin_url is the link of your thread, as its tools give it (t3-thread://v2/...). " +
	"Give the person the url from the result, and read the answers later with track_get_form. " +
	"With async, you don't need the person to tell you they have answered. The result's wait_url says when the form is no longer open: GET it with ?wait=50 from a background command, and again while its status is still open. It needs no credentials and returns only {\"status\"}. Keep wait_url, because it is shown only once. Without a way to run a command, call track_get_form with wait_seconds instead. " +
	"Never ask for a password, key or token: every member of the project can read a form's answers. " +
	"Question types: single_choice and multi_choice (each with options, and allow_other for a free-text Other), confirm (one checkbox, for \"I've done this\" or \"Go ahead\"), text, and file (answered by attaching at least one file: a photo, a recording or a document; it takes no options and no default). Every question also lets the person attach files to their answer. Fetch them later with track_create_form_file_url. " +
	"A question can show up to 6 files (media: object refs such as object-12) and each option of a choice question can show one (media on the option), for example screenshots, design options or a recording to listen to; attachments adds files that belong to the form as a whole. Upload the files first: call track_create_form_upload_url and put the object refs its uploads return here. A form carries at most 20 files, and every file must be one you uploaded for it. " +
	"A form's questions can't be edited after it is created."

// mcpCreateFormUploadURLDescription says how to get files into a form, because
// an agent can't send a file through a tool call.
const mcpCreateFormUploadURLDescription = "Get a URL to upload images, audio, video or other files for a form you are about to create. " +
	"Send each file from a shell with `curl -sS -F file=@PATH \"$upload_url\"`; each upload returns {\"object\":\"object-N\"}. " +
	"Put those refs in a question's media, an option's media or the form's attachments when you call track_create_form. " +
	"The URL needs no credentials, lasts 30 minutes and takes 20 files of up to 25 MB each. Uploads that no form uses within a day are deleted. " +
	"Keep the URL to yourself: whoever holds it can add files to your uploads until it expires, and it is shown only once."

// mcpCreateFormFileURLDescription says how to fetch a file of a form, because
// an agent can't receive a file through a tool result.
const mcpCreateFormFileURLDescription = "Get a short-lived URL for one file of a form: a file the person attached to their answer, or one of your own media. " +
	"Fetch it from a shell with `curl -sS -o FILE \"$download_url\"` and open the saved file. " +
	"The URL needs no credentials and lasts 10 minutes. Keep it to yourself: whoever holds it can read that one file until it expires, and it is shown only once."

// mcpAnswerFormDescription says who may answer and what the answer is marked
// as, because a form usually asks a person for a decision that is theirs.
const mcpAnswerFormDescription = "Answer and submit, in one step, a form addressed to you: the account this connection acts for is the form's assignee. " +
	"Answer only when the form is meant for an agent, or when its assignee asked you to answer for them: a form usually asks a person for a decision that is theirs. " +
	"Find the forms waiting on you with track_list_inbox, and read the questions with track_get_form and include_definition, which gives each question's id and its options' ids. " +
	"answers maps a question id to its answer: selected with option ids for a choice question (other stands for the Other option, with its text in other), checked for a confirm question, text for a text question, and an optional note on any of them. " +
	"A question you leave out keeps its answer, which starts as the suggested one, so a call with no answers accepts every suggestion. comment sets the form's closing note. " +
	"Every required question must end up answered: if one is not, nothing is saved and the error names the questions still missing. " +
	"The form is submitted and records submitted_via mcp, so whoever reads it can tell an agent answered. " +
	"There is no way to save answers here without submitting, or to reopen a form: an open form never holds answers an agent wrote for a person to submit as their own. The form must be open; its assignee reopens a submitted one on its page. " +
	"A file question can't be answered here: files are attached in the browser."

type mcpAnswerFormInput struct {
	mcpFormInput
	Answers model.FormAnswers `json:"answers,omitempty" jsonschema:"answers by question id; a question left out keeps its current answer"`
	Comment *string           `json:"comment,omitempty" jsonschema:"the form's closing note, replacing the one already there"`
}

type mcpFormFileURLInput struct {
	mcpFormInput
	Object string `json:"object" jsonschema:"object ref of the file, for example object-12, as listed in responses[].files or attachments of track_get_form"`
}

type mcpFormInput struct {
	mcpProjectInput
	Form string `json:"form" jsonschema:"form ref, for example form-1"`
}

type mcpGetFormInput struct {
	mcpFormInput
	IncludeDefinition bool `json:"include_definition,omitempty" jsonschema:"also return the questions as they were defined and the raw answers by question id"`
	WaitSeconds       int  `json:"wait_seconds,omitempty" jsonschema:"hold the call for up to this many seconds (50 at most) while the form is still open, and return as soon as it is submitted or cancelled; call again to keep waiting"`
}

type mcpCreateFormInput struct {
	mcpProjectInput
	Title       string         `json:"title" jsonschema:"what the form is about, 1 to 200 characters"`
	Description string         `json:"description,omitempty" jsonschema:"optional Markdown: what is blocked and why"`
	Issue       string         `json:"issue,omitempty" jsonschema:"optional ref of the issue the form is about, for example TRACK-123; it must be in this project"`
	AssigneeID  *string        `json:"assignee_id,omitempty" jsonschema:"user id of the project member who answers; defaults to you"`
	OriginLabel string         `json:"origin_label,omitempty" jsonschema:"short name of the thread or session that is asking, so the person knows where to return"`
	OriginURL   string         `json:"origin_url,omitempty" jsonschema:"https link back to that thread, or its T3 Code link (t3-thread://v2/...), when it has one"`
	Kind        model.FormKind `json:"kind,omitempty" jsonschema:"continuation: your thread stops here and a new one carries on from continuation_prompt; async: your thread keeps working and needs origin_label"`

	ContinuationPrompt string `json:"continuation_prompt,omitempty" jsonschema:"required for continuation, refused otherwise: what a new thread needs to carry on, at most 4000 characters"`

	Sections    []model.FormSection `json:"sections" jsonschema:"the questions, in one or more sections; several sections are shown as steps"`
	Attachments []string            `json:"attachments,omitempty" jsonschema:"object refs, such as object-12, of files you uploaded with an upload URL, to show the person besides the media of questions and options; at most 20 files in all"`
}

type mcpListInboxInput struct {
	mcpPageInput
	State string `json:"state,omitempty" jsonschema:"todo (the default) or done"`
}

type mcpListFormsInput struct {
	mcpProjectInput
	mcpPageInput
	Statuses   []string `json:"statuses,omitempty" jsonschema:"any of open, submitted, acknowledged, cancelled"`
	Issue      string   `json:"issue,omitempty" jsonschema:"only forms about this issue ref, for example TRACK-123"`
	AssigneeID *string  `json:"assignee_id,omitempty" jsonschema:"only forms waiting on, or answered by, this user id"`
}

// mcpFormBrief is a form without its definition and raw answers, which
// responses already carries question by question. It is what the form tools
// return unless the caller asks for the definition.
type mcpFormBrief struct {
	model.FormSummary
	Description  string                   `json:"description"`
	Comment      string                   `json:"comment"`
	SubmittedVia *model.FormSubmitSurface `json:"submitted_via"`
	URL          string                   `json:"url"`
	WaitURL      string                   `json:"wait_url,omitempty"`
	Responses    []formAnswerViewResponse `json:"responses"`
	Attachments  []formAttachmentResponse `json:"attachments"`
}

func (s *Server) mcpFormBrief(form model.Form) mcpFormBrief {
	full := s.formResponse(form)
	return mcpFormBrief{
		FormSummary:  form.Summary(),
		Description:  form.Description,
		Comment:      form.Comment,
		SubmittedVia: form.SubmittedVia,
		URL:          full.URL,
		Responses:    full.Responses,
		Attachments:  full.Attachments,
	}
}

func (s *Server) mcpFormOutput(form model.Form, includeDefinition bool) mcpToolOutput {
	if includeDefinition {
		return mcpToolOutput{"form": s.formResponse(form)}
	}
	return mcpToolOutput{"form": s.mcpFormBrief(form)}
}

// errMCPFormWaitsFull refuses a wait when too many calls already wait on the
// form.
var errMCPFormWaitsFull = mcpAppError{Code: "rate_limited", Message: errFormWaitsFull.Error()}

// mcpFormError reports a problem the caller should fix as a validation
// error, and passes every other error through.
func mcpFormError(err error) error {
	if msg, ok := formErrorMessage(err); ok {
		return validationError(msg)
	}
	return err // defensive: the caller's problems are caught above; what is left is a concurrent delete or DB outage
}

// mcpFormProject resolves a project for one of its members. Anyone who can't
// read the project is refused as by every project tool; a reader who isn't a
// member is told nothing is there, as for a form that doesn't exist.
func (s *Server) mcpFormProject(ctx context.Context, auth authContext, input mcpProjectInput) (model.Project, store.ProjectPermissions, error) {
	project, err := s.mcpProject(ctx, auth, input)
	if err != nil {
		return model.Project{}, store.ProjectPermissions{}, err
	}
	permissions, err := s.mcpReadPermissions(ctx, auth, project.ID)
	if err != nil {
		return model.Project{}, store.ProjectPermissions{}, err // defensive: mcpProject just checked read access
	}
	if !permissions.CanReadMembersOnly {
		return model.Project{}, store.ProjectPermissions{}, store.ErrNotFound
	}
	return project, permissions, nil
}

// mcpForm resolves a form for a member of its project.
func (s *Server) mcpForm(ctx context.Context, auth authContext, input mcpFormInput) (model.Form, store.ProjectPermissions, error) {
	project, permissions, err := s.mcpFormProject(ctx, auth, input.mcpProjectInput)
	if err != nil {
		return model.Form{}, store.ProjectPermissions{}, err
	}
	number, err := mcpTypedRef(input.Form, "form")
	if err != nil {
		return model.Form{}, store.ProjectPermissions{}, err
	}
	form, err := s.store.GetFormByProjectNumber(ctx, project.ID, number)
	if err != nil {
		return model.Form{}, store.ProjectPermissions{}, err
	}
	return form, permissions, nil
}

// mcpWritableForm resolves a form for a member who can write to its project.
func (s *Server) mcpWritableForm(ctx context.Context, auth authContext, input mcpFormInput) (model.Form, error) {
	form, permissions, err := s.mcpForm(ctx, auth, input)
	if err != nil {
		return model.Form{}, err
	}
	if !permissions.CanWrite {
		return model.Form{}, errMCPForbidden
	}
	return form, nil
}

// errMCPFormNotAssignee refuses a member who is not the one the form asks.
var errMCPFormNotAssignee = mcpAppError{Code: "forbidden", Message: "only the form's assignee can answer it"}

// mcpAnswerableForm resolves a form for the one account that may answer it:
// its assignee. Any token of theirs will do, a connector's included, because
// what an agent answers through MCP is submitted in the same step and
// recorded as submitted through MCP. REST still refuses a connector
// (answerableFormFromRoute), so a form marked web or api was submitted with
// the person's own session or API token.
func (s *Server) mcpAnswerableForm(ctx context.Context, auth authContext, input mcpFormInput) (model.Form, error) {
	form, _, err := s.mcpForm(ctx, auth, input)
	if err != nil {
		return model.Form{}, err
	}
	if form.AssigneeID != auth.User.ID {
		return model.Form{}, errMCPFormNotAssignee
	}
	return form, nil
}

func mcpFormUserID(raw *string) (*uuid.UUID, error) {
	if raw == nil {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		return nil, validationError("assignee_id must be a user id")
	}
	return &id, nil
}

func (s *Server) mcpCreateForm(ctx context.Context, req *mcp.CallToolRequest, input mcpCreateFormInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	project, permissions, err := s.mcpFormProject(ctx, auth, input.mcpProjectInput)
	if err != nil {
		return nil, err
	}
	if !permissions.CanWrite {
		return nil, errMCPForbidden
	}
	issueID, err := s.formIssueID(ctx, project, input.Issue)
	if err != nil {
		return nil, mcpFormError(err)
	}
	assigneeID := auth.User.ID
	if given, err := mcpFormUserID(input.AssigneeID); err != nil {
		return nil, err
	} else if given != nil {
		assigneeID = *given
	}
	attachments, err := model.ParseFormAttachments(input.Attachments)
	if err != nil {
		return nil, mcpFormError(err)
	}
	waitKey, waitKeyHash := newFormWaitKey()
	form, err := s.store.CreateForm(ctx, store.CreateFormParams{
		ProjectID:   project.ID,
		IssueID:     issueID,
		Title:       input.Title,
		Description: input.Description,
		Definition:  model.FormDefinition{Sections: input.Sections},
		AssigneeID:  assigneeID,
		CreatedByID: auth.User.ID,
		OriginLabel: input.OriginLabel,
		OriginURL:   input.OriginURL,
		Kind:        input.Kind,
		WaitKeyHash: waitKeyHash,

		ContinuationPrompt:      input.ContinuationPrompt,
		AttachmentObjectNumbers: attachments,
	})
	if err != nil {
		return nil, mcpFormError(err)
	}
	created := s.mcpFormBrief(form)
	created.WaitURL = s.formWaitURL(waitKey)
	return mcpToolOutput{"form": created}, nil
}

func (s *Server) mcpCreateFormUploadURL(ctx context.Context, req *mcp.CallToolRequest, input mcpProjectInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	project, permissions, err := s.mcpFormProject(ctx, auth, input)
	if err != nil {
		return nil, err
	}
	if !permissions.CanWrite {
		return nil, errMCPForbidden
	}
	created, err := s.newFormUploadURL(ctx, project.ID, auth.User.ID)
	if err != nil {
		return nil, err // defensive: the project was just resolved; only a concurrent delete or DB outage fails here
	}
	return mcpToolOutput{
		"upload_url":     created.UploadURL,
		"expires_at":     created.ExpiresAt,
		"max_files":      created.MaxFiles,
		"max_file_bytes": created.MaxFileBytes,
	}, nil
}

func (s *Server) mcpCreateFormFileURL(ctx context.Context, req *mcp.CallToolRequest, input mcpFormFileURLInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	form, _, err := s.mcpForm(ctx, auth, input.mcpFormInput)
	if err != nil {
		return nil, err
	}
	number, err := mcpTypedRef(input.Object, "object")
	if err != nil {
		return nil, err
	}
	created, err := s.newFormFileURL(ctx, form, number, auth.User.ID)
	if err != nil {
		return nil, err
	}
	return mcpToolOutput{
		"download_url": created.DownloadURL,
		"expires_at":   created.ExpiresAt,
		"filename":     created.Filename,
		"content_type": created.ContentType,
		"byte_size":    created.ByteSize,
	}, nil
}

func (s *Server) mcpGetForm(ctx context.Context, req *mcp.CallToolRequest, input mcpGetFormInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	wait, err := s.formWaitDuration(input.WaitSeconds)
	if err != nil {
		return nil, validationError("wait_seconds must be a whole number of seconds, 0 or more")
	}
	form, _, err := s.mcpForm(ctx, auth, input.mcpFormInput)
	if err != nil {
		return nil, err
	}
	if wait > 0 && form.Status == model.FormStatusOpen {
		// Each read goes back through mcpForm, so someone who stops being a
		// member while they wait is refused exactly as on a call without a wait.
		_, err := s.waitWhileFormOpen(ctx, form.ID, wait, func(ctx context.Context) (model.FormStatus, error) {
			latest, _, err := s.mcpForm(ctx, auth, input.mcpFormInput)
			if err != nil {
				return "", err
			}
			form = latest
			return form.Status, nil
		})
		if errors.Is(err, errFormWaitsFull) {
			return nil, errMCPFormWaitsFull
		}
		if err != nil {
			return nil, err
		}
	}
	return s.mcpFormOutput(form, input.IncludeDefinition), nil
}

func (s *Server) mcpListForms(ctx context.Context, req *mcp.CallToolRequest, input mcpListFormsInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	project, _, err := s.mcpFormProject(ctx, auth, input.mcpProjectInput)
	if err != nil {
		return nil, err
	}
	limit, err := mcpLimit(input.Limit)
	if err != nil {
		return nil, validationError(err.Error())
	}
	params := store.ListProjectFormsParams{ProjectID: project.ID, Limit: limit}
	if input.Cursor != "" {
		var c store.FormsCursor
		if err := decodeCursor(input.Cursor, &c); err != nil {
			return nil, validationError(err.Error())
		}
		params.Cursor = &c
	}
	if params.Statuses, err = parseFormStatusFilters(input.Statuses); err != nil {
		return nil, validationError(err.Error())
	}
	if params.AssigneeID, err = mcpFormUserID(input.AssigneeID); err != nil {
		return nil, err
	}
	if params.IssueID, err = s.formIssueID(ctx, project, input.Issue); err != nil {
		return nil, mcpFormError(err)
	}
	forms, hasMore, err := s.store.ListProjectForms(ctx, params)
	if err != nil {
		return nil, err // defensive: the project was just resolved; only a concurrent delete or DB outage fails here
	}
	return mcpPageOut(s.formSummaryResponses(forms), formsNextCursor(forms, hasMore)), nil
}

func (s *Server) mcpAcknowledgeForm(ctx context.Context, req *mcp.CallToolRequest, input mcpFormInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	form, err := s.mcpWritableForm(ctx, auth, input)
	if err != nil {
		return nil, err
	}
	acknowledged, err := s.store.AcknowledgeForm(ctx, form.ID)
	if err != nil {
		return nil, err
	}
	return s.mcpFormOutput(acknowledged, false), nil
}

func (s *Server) mcpCancelForm(ctx context.Context, req *mcp.CallToolRequest, input mcpFormInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	form, err := s.mcpWritableForm(ctx, auth, input)
	if err != nil {
		return nil, err
	}
	cancelled, err := s.store.CancelForm(ctx, form.ID)
	if err != nil {
		return nil, err
	}
	return s.mcpFormOutput(cancelled, false), nil
}

func (s *Server) mcpAnswerForm(ctx context.Context, req *mcp.CallToolRequest, input mcpAnswerFormInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	form, err := s.mcpAnswerableForm(ctx, auth, input.mcpFormInput)
	if err != nil {
		return nil, err
	}
	// One store call saves and submits, so nothing an agent wrote is left on
	// an open form for the person to submit as their own.
	submitted, err := s.store.AnswerAndSubmitForm(ctx, store.AnswerAndSubmitFormParams{
		FormID:     form.ID,
		AssigneeID: auth.User.ID,
		Answers:    input.Answers,
		Comment:    input.Comment,
		Via:        model.FormSubmitMCP,
	})
	if err != nil {
		return nil, mcpFormError(err)
	}
	return s.mcpFormOutput(submitted, false), nil
}

func (s *Server) mcpListInbox(ctx context.Context, req *mcp.CallToolRequest, input mcpListInboxInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err
	}
	state, err := parseInboxState(input.State)
	if err != nil {
		return nil, validationError(err.Error())
	}
	limit, err := mcpLimit(input.Limit)
	if err != nil {
		return nil, validationError(err.Error())
	}
	params := store.ListInboxFormsParams{UserID: auth.User.ID, State: state, Limit: limit}
	if input.Cursor != "" {
		var c store.InboxCursor
		if err := decodeCursor(input.Cursor, &c); err != nil {
			return nil, validationError(err.Error())
		}
		params.Cursor = &c
	}
	forms, hasMore, err := s.store.ListInboxForms(ctx, params)
	if err != nil {
		return nil, err // defensive: only a DB outage fails here
	}
	return mcpPageOut(s.formSummaryResponses(forms), inboxNextCursor(state, forms, hasMore)), nil
}
