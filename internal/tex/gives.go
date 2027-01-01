package tex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The kinds of thing a project or a role is given one of.
const (
	KindKnowledgeBase = "knowledge_base"
	KindTool          = "tool"
	KindSource        = "source"
	KindSlackChannel  = "slack_channel"
)

// FeedSource begins the source of events that a feed is: feed/<name>.
const FeedSource = "feed/"

// Uses is what a project has of one kind: every one, or those named.
type Uses struct {
	All  bool
	Only []string
}

func (u *Uses) UnmarshalJSON(raw []byte) error {
	if bytes.Equal(raw, []byte(`"all"`)) {
		*u = Uses{All: true}
		return nil
	}
	*u = Uses{}
	return json.Unmarshal(raw, &u.Only)
}

func (u Uses) Has(thing string) bool { return u.All || slices.Contains(u.Only, thing) }

// ProjectUses is what a project has, and whether it is archived.
type ProjectUses struct {
	KnowledgeBases Uses            `json:"knowledge_bases"`
	Tools          Uses            `json:"tools"`
	Sources        Uses            `json:"sources"`
	SlackChannels  Uses            `json:"slack_channels"`
	Archived       json.RawMessage `json:"archived"`
}

// Of is what the project has of kind.
func (p ProjectUses) Of(kind string) Uses {
	switch kind {
	case KindKnowledgeBase:
		return p.KnowledgeBases
	case KindTool:
		return p.Tools
	case KindSource:
		return p.Sources
	default:
		return p.SlackChannels
	}
}

func (c *Client) GetProjectUses(ctx context.Context, id string) (ProjectUses, error) {
	var p ProjectUses
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(id), nil, &p)
	return p, err
}

// thingPath is thing in a path, where a feed's source keeps its slash.
func thingPath(kind, thing string) string {
	parts := strings.Split(thing, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return kind + "/" + strings.Join(parts, "/")
}

func projectHas(id, kind, thing string) string {
	return "/v1/projects/" + url.PathEscape(id) + "/has/" + thingPath(kind, thing)
}

// one is do for a route that gives or takes one thing. A Tex from before it
// had them answers 404 with no words, where a later one says what is missing.
func (c *Client) one(ctx context.Context, method, path string) error {
	err := c.do(ctx, method, path, nil, nil)
	if e := (*Error)(nil); errors.As(err, &e) && e.Status == http.StatusNotFound && e.Message == "" {
		return ErrOldTex
	}
	return err
}

// ErrOldTex is that Tex has no route for what was asked.
var ErrOldTex = errors.New("this needs a newer Tex than the one at the provider's url, which cannot give or take one thing at a time")

// GiveProject has the project, by id, have thing too. One it has already stays.
func (c *Client) GiveProject(ctx context.Context, id, kind, thing string) error {
	return c.one(ctx, http.MethodPut, projectHas(id, kind, thing))
}

// TakeFromProject takes thing from the project. Tex refuses (409) while one of
// the project's agents uses it.
func (c *Client) TakeFromProject(ctx context.Context, id, kind, thing string) error {
	return c.one(ctx, http.MethodDelete, projectHas(id, kind, thing))
}

func roleHas(role, kind, thing string) string {
	return "/v1/roles/" + url.PathEscape(role) + "/has/" + thingPath(kind, thing)
}

// RolesWith is the roles that have thing.
func (c *Client) RolesWith(ctx context.Context, kind, thing string) ([]string, error) {
	var got struct {
		Roles []string `json:"roles"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/access/"+thingPath(kind, thing), nil, &got)
	return got.Roles, err
}

// GiveRole has the role have thing too. One it has already stays.
func (c *Client) GiveRole(ctx context.Context, role, kind, thing string) error {
	return c.one(ctx, http.MethodPut, roleHas(role, kind, thing))
}

// TakeFromRole takes thing from the role.
func (c *Client) TakeFromRole(ctx context.Context, role, kind, thing string) error {
	return c.one(ctx, http.MethodDelete, roleHas(role, kind, thing))
}
