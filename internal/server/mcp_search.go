package server

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bradleymackey/track-slash/internal/store"
)

const mcpSearchDescription = "Search issues by title, and projects by key or name, across the projects you own or belong to. " +
	"A query like KEY-12 finds that issue first, then titles that equal it, start with it, have a word that starts with it, or contain all its words. " +
	"Set owner and key to add a project you can read, such as a public one opened by link, whose matches rank first; with only_project, search just that project. " +
	"Returns issues (each with its project and why it matched), projects, issue_count (capped at 1000) and next_offset: pass it as offset for the next page. " +
	"Private issues appear only to a project's members."

type mcpSearchInput struct {
	Query       string `json:"query" jsonschema:"words to find in issue titles and project names, or an issue ref such as KEY-12; 1 to 100 characters"`
	Owner       string `json:"owner,omitempty" jsonschema:"owner username of a project to include; give it with key"`
	Key         string `json:"key,omitempty" jsonschema:"key of the project to include; give it with owner"`
	OnlyProject bool   `json:"only_project,omitempty" jsonschema:"search only the project named by owner and key"`
	Limit       int    `json:"limit,omitempty" jsonschema:"issues per page, 1 to 50, defaults to 20"`
	Offset      int    `json:"offset,omitempty" jsonschema:"issues to skip, 0 to 500, defaults to 0"`
}

func (s *Server) mcpSearch(ctx context.Context, req *mcp.CallToolRequest, input mcpSearchInput) (mcpToolOutput, error) {
	ctx, auth, err := s.mcpAuth(ctx, req)
	if err != nil {
		return nil, err // defensive: the MCP transport only reaches a tool with a verified token
	}
	request := searchRequest{User: &auth.User, Query: input.Query, Limit: input.Limit, Offset: input.Offset, OnlyProject: input.OnlyProject}
	switch {
	case input.Owner != "" || input.Key != "":
		owner, err := normalizeMCPOwner(input.Owner)
		if err != nil {
			return nil, err
		}
		key, err := normalizeMCPProjectKey(input.Key)
		if err != nil {
			return nil, err
		}
		request.Project = &searchProjectRef{Owner: owner, Key: key}
	case input.OnlyProject:
		return nil, validationError("only_project needs owner and key")
	}
	resp, err := s.runSearch(ctx, request)
	switch {
	case errors.Is(err, errSearchForbidden):
		return nil, errMCPForbidden
	case errors.Is(err, store.ErrInvalidSearch):
		return nil, validationError(err.Error())
	case err != nil:
		return nil, err
	}
	return resp.mcpOutput(), nil
}
