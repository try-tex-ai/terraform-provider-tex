package tex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ManagedBy is the Tex-Managed-By header every write carries, so Tex
// records that Terraform manages what it writes and the console warns
// before an edit the next apply would undo.
const ManagedBy = "terraform"

type Client struct {
	base string
	key  string
	http *http.Client
}

// Every client's connections. They are not http.DefaultTransport's, whose idle
// ones a httptest.Server closes as it closes, under another test's request.
var transport = http.DefaultTransport.(*http.Transport).Clone()

func NewClient(baseURL, key string) *Client {
	return &Client{
		base: strings.TrimRight(baseURL, "/"),
		key:  key,
		http: &http.Client{Timeout: 30 * time.Second, Transport: transport},
	}
}

type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("Tex answered %d: %s", e.Status, e.Message)
}

func IsNotFound(err error) bool { return HasStatus(err, http.StatusNotFound) }

// HasStatus is whether err is Tex's answer with that status.
func HasStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// ValidateAgent asks Tex whether it would take spec, with nothing saved. The
// warnings are of what its project does not have yet, which an apply may give it.
func (c *Client) ValidateAgent(ctx context.Context, spec AgentSpec) (warnings []string, err error) {
	var got struct {
		Warnings []string `json:"warnings"`
	}
	err = c.do(ctx, http.MethodPost, "/v1/validate/agent", spec.Normalized(), &got)
	return got.Warnings, err
}

func (c *Client) GetAgent(ctx context.Context, name string) (Agent, error) {
	var a Agent
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(name), nil, &a)
	return a, err
}

func (c *Client) PutAgent(ctx context.Context, spec AgentSpec) (Agent, error) {
	var a Agent
	err := c.do(ctx, http.MethodPut, "/v1/agents/"+url.PathEscape(spec.Agent), spec.Normalized(), &a)
	return a, err
}

// Listed is an agent as the list of them has it, its project by id.
type Listed struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Project string `json:"project"`
}

func (c *Client) Agents(ctx context.Context) ([]Listed, error) {
	var all []Listed
	err := c.do(ctx, http.MethodGet, "/v1/agents", nil, &all)
	for i, a := range all {
		if a.ID == "" { // Tex says an id only where it is not the name.
			all[i].ID = a.Agent
		}
		if a.Project == "" { // An org with no other project
			all[i].Project = General
		}
	}
	return all, err
}

// PutAgentAt saves spec as the agent whose id is id.
func (c *Client) PutAgentAt(ctx context.Context, id string, spec AgentSpec) (Agent, error) {
	var a Agent
	spec.Agent = id
	err := c.do(ctx, http.MethodPut, "/v1/agents/"+url.PathEscape(id), spec.Normalized(), &a)
	return a, err
}

func (c *Client) DeleteAgent(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/agents/"+url.PathEscape(name), nil, nil)
}

func (c *Client) GetProject(ctx context.Context, id string) (Project, error) {
	var p Project
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(id), nil, &p)
	return p, err
}

func (c *Client) ValidateKnowledgeBase(ctx context.Context, spec KnowledgeBaseSpec) error {
	return c.do(ctx, http.MethodPost, "/v1/validate/knowledge_base", spec, nil)
}

func (c *Client) GetKnowledgeBase(ctx context.Context, name string) (KnowledgeBase, error) {
	var w KnowledgeBase
	err := c.do(ctx, http.MethodGet, "/v1/knowledge-bases/"+url.PathEscape(name), nil, &w)
	return w, err
}

func (c *Client) PutKnowledgeBase(ctx context.Context, spec KnowledgeBaseSpec) (KnowledgeBase, error) {
	var w KnowledgeBase
	err := c.do(ctx, http.MethodPut, "/v1/knowledge-bases/"+url.PathEscape(spec.Name), spec, &w)
	return w, err
}

// Seed is a knowledge base's starting pages, by path, and the message
// its revision carries.
type Seed struct {
	Pages   map[string]string `json:"pages"`
	Message string            `json:"message,omitempty"`
}

// Seeded is what Tex did with each page of a seed.
type Seeded struct {
	Revision  *int64   `json:"revision"`
	Added     []string `json:"added"`
	Updated   []string `json:"updated"`
	Unchanged []string `json:"unchanged"`
	Kept      []string `json:"kept"`
	Gone      []string `json:"gone"`
}

// SeedKnowledgeBase writes knowledge base name's seed: each page that is
// missing and was never seeded, and each still as a seed last wrote it.
// A page someone changed, deleted or moved since stays as it is.
func (c *Client) SeedKnowledgeBase(ctx context.Context, name string, seed Seed) (Seeded, error) {
	var s Seeded
	err := c.do(ctx, http.MethodPut, "/v1/knowledge-bases/"+url.PathEscape(name)+"/seed", seed, &s)
	return s, err
}

func (c *Client) DeleteKnowledgeBase(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/knowledge-bases/"+url.PathEscape(name), nil, nil)
}

func (c *Client) GetTool(ctx context.Context, name string) (Tool, error) {
	var t Tool
	err := c.do(ctx, http.MethodGet, "/v1/mcp-servers/"+url.PathEscape(name), nil, &t)
	return t, err
}

func (c *Client) PutTool(ctx context.Context, spec ToolSpec) (Tool, error) {
	var t Tool
	err := c.do(ctx, http.MethodPut, "/v1/mcp-servers/"+url.PathEscape(spec.Name), spec.Normalized(), &t)
	return t, err
}

// DeleteTool deletes tool name. Tex first saves each agent that uses it
// without it, and answers those agents' names.
func (c *Client) DeleteTool(ctx context.Context, name string) ([]string, error) {
	var answer struct {
		AgentsChanged []string `json:"agents_changed"`
	}
	err := c.do(ctx, http.MethodDelete, "/v1/mcp-servers/"+url.PathEscape(name), nil, &answer)
	return answer.AgentsChanged, err
}

// SetToolCredential makes value the credential of tool name, whose record
// names its kind. Tex keeps it in the org's vault and never answers it.
func (c *Client) SetToolCredential(ctx context.Context, name, value string) error {
	return c.do(ctx, http.MethodPut, "/v1/mcp-servers/"+url.PathEscape(name)+"/credential", map[string]string{"value": value}, nil)
}

// RemoveToolCredential removes the tool's credential's value; nothing to
// remove is no error.
func (c *Client) RemoveToolCredential(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/mcp-servers/"+url.PathEscape(name)+"/credential", nil, nil)
}

func (c *Client) GetToolCredential(ctx context.Context, name string) (CredentialShown, error) {
	var s CredentialShown
	err := c.do(ctx, http.MethodGet, "/v1/mcp-servers/"+url.PathEscape(name)+"/credential", nil, &s)
	return s, err
}

// ModelKey is one provider's key as Tex shows it: never the key.
type ModelKey struct {
	Set   bool    `json:"set"`
	In    *string `json:"in"`
	SetBy *string `json:"set_by"`
	SetAt *string `json:"set_at"`
	Last4 *string `json:"last4"`
	// KeptData is OpenRouter's alone.
	KeptData KeptData `json:"kept_data"`
}

// KeptData is whether the org's agents may use OpenRouter models whose
// hosts may keep data, and who allowed it, when.
type KeptData struct {
	Allowed bool    `json:"allowed"`
	By      *string `json:"by"`
	At      *string `json:"at"`
}

func (c *Client) PutKeptData(ctx context.Context, allowed bool) error {
	return c.do(ctx, http.MethodPut, "/v1/model-keys/openrouter/kept-data", map[string]bool{"allowed": allowed}, nil)
}

func (c *Client) ModelKeys(ctx context.Context) (map[string]ModelKey, error) {
	var keys map[string]ModelKey
	err := c.do(ctx, http.MethodGet, "/v1/model-keys", nil, &keys)
	return keys, err
}

// PutModelKey makes key the org's key of provider, anthropic, openai or
// openrouter.
// Tex checks it with the provider first.
func (c *Client) PutModelKey(ctx context.Context, provider, key string) error {
	return c.do(ctx, http.MethodPut, "/v1/model-keys/"+url.PathEscape(provider), map[string]string{"key": key}, nil)
}

func (c *Client) DeleteModelKey(ctx context.Context, provider string) error {
	return c.do(ctx, http.MethodDelete, "/v1/model-keys/"+url.PathEscape(provider), nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPut || method == http.MethodDelete {
		req.Header.Set("Tex-Managed-By", ManagedBy)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(raw))
		}
		return &Error{Status: resp.StatusCode, Message: e.Error}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: reading Tex's answer: %w", method, path, err)
	}
	return nil
}
