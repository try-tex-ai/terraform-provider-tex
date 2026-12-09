package tex

import (
	"context"
	"net/http"
	"net/url"
)

// ToolPolicy is one policy an admin set on a tool's function: auto, approve
// or never, for every agent of the org, or for one agent over that.
type ToolPolicy struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
	// Agent is the one agent it is set for; nil for every agent.
	Agent  *string `json:"agent"`
	Policy string  `json:"policy"`
	SetBy  string  `json:"set_by"`
	SetAt  string  `json:"set_at"`
}

// ToolPolicies lists every policy the org's admins set; a function with
// none has its tool's default.
func (c *Client) ToolPolicies(ctx context.Context) ([]ToolPolicy, error) {
	var policies []ToolPolicy
	err := c.do(ctx, http.MethodGet, "/api/tool-policies", nil, &policies)
	return policies, err
}

// PutToolPolicy sets server's function tool to policy, or back to its
// default when policy is nil: for every agent when agent is nil, or for
// that agent alone, over the org's.
func (c *Client) PutToolPolicy(ctx context.Context, server, tool string, agent, policy *string) error {
	body := map[string]*string{"policy": policy}
	if agent != nil {
		body["agent"] = agent
	}
	return c.do(ctx, http.MethodPut, "/api/tool-policies/"+url.PathEscape(server)+"/"+url.PathEscape(tool), body, nil)
}

// GitHubWebhook is where the org's GitHub webhook delivers and whether its
// secret is set.
type GitHubWebhook struct {
	Path        string `json:"path"`
	ContentType string `json:"content_type"`
	Secret      struct {
		Set      bool    `json:"set"`
		Settable bool    `json:"settable"`
		SetBy    *string `json:"set_by"`
		SetAt    *string `json:"set_at"`
	} `json:"secret"`
}

// Webhook shows the org's webhook from source: github, stripe or hook.
func (c *Client) Webhook(ctx context.Context, source string) (GitHubWebhook, error) {
	var w GitHubWebhook
	err := c.do(ctx, http.MethodGet, "/v1/webhooks/"+source, nil, &w)
	return w, err
}

// PutWebhookSecret sets the secret the source signs the org's webhook
// deliveries with. Tex keeps it in the org's vault and never answers it.
func (c *Client) PutWebhookSecret(ctx context.Context, source, secret string) error {
	return c.do(ctx, http.MethodPut, "/v1/webhooks/"+source+"/secret", map[string]string{"secret": secret}, nil)
}

// DeleteWebhookSecret removes it: Tex refuses every delivery after.
func (c *Client) DeleteWebhookSecret(ctx context.Context, source string) error {
	return c.do(ctx, http.MethodDelete, "/v1/webhooks/"+source+"/secret", nil, nil)
}

func (c *Client) GitHubWebhook(ctx context.Context) (GitHubWebhook, error) {
	return c.Webhook(ctx, "github")
}

// PutGitHubWebhookSecret sets the secret GitHub signs the org's webhook
// deliveries with.
func (c *Client) PutGitHubWebhookSecret(ctx context.Context, secret string) error {
	return c.PutWebhookSecret(ctx, "github", secret)
}

// DeleteGitHubWebhookSecret removes it: Tex refuses every delivery after.
func (c *Client) DeleteGitHubWebhookSecret(ctx context.Context) error {
	return c.DeleteWebhookSecret(ctx, "github")
}
