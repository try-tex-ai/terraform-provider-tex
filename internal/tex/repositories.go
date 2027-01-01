package tex

import (
	"context"
	"net/http"
	"net/url"
)

// Repository is a GitHub repository a project uses, by owner/name, and
// whether its agents read it or write to it too.
type Repository struct {
	Name  string `json:"name"`
	Level string `json:"level"`
}

// The levels of a Repository.
const (
	Reads  = "read"
	Writes = "write"
)

// ProjectRepositories is every repository a project uses.
type ProjectRepositories struct {
	Repositories []Repository `json:"repositories"`
	// Warnings is what is left to do before agents can use them. Tex sends it
	// only in answer to a PUT.
	Warnings []string `json:"warnings,omitempty"`
}

// Projects is the org's projects, without the archived ones.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var all []Project
	err := c.do(ctx, http.MethodGet, "/v1/projects", nil, &all)
	return all, err
}

func repositoriesOf(project string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/repositories"
}

func (c *Client) GetProjectRepositories(ctx context.Context, project string) (ProjectRepositories, error) {
	var got ProjectRepositories
	err := c.do(ctx, http.MethodGet, repositoriesOf(project), nil, &got)
	return got, err
}

// PutProjectRepositories has the project, by id, use all and no others.
func (c *Client) PutProjectRepositories(ctx context.Context, project string, all []Repository) (ProjectRepositories, error) {
	if all == nil {
		all = []Repository{}
	}
	var got ProjectRepositories
	err := c.do(ctx, http.MethodPut, repositoriesOf(project), ProjectRepositories{Repositories: all}, &got)
	return got, err
}
