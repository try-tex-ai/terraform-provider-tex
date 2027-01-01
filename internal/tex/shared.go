package tex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// The settings a project gives every agent in it, as an agent's LeavesOut
// names them.
const (
	SharedInstructions = "instructions"
	SharedNotify       = "notify"
	SharedSkills       = "skills"
)

// SharedSettingNames is every one of them.
var SharedSettingNames = []string{SharedInstructions, SharedNotify, SharedSkills}

// SharedSettings is what a project gives every agent in it, beside what each
// agent has of its own. Each save that changes them is a version.
type SharedSettings struct {
	Version      int64        `json:"version"`
	Instructions string       `json:"instructions"`
	Notify       *Notify      `json:"notify"`
	Skills       []AgentSkill `json:"skills"`
}

// SharedEdit is a change of them. What is nil stays as it is; empty takes it
// off.
type SharedEdit struct {
	Instructions *string       `json:"instructions,omitempty"`
	Notify       *Notify       `json:"notify,omitempty"`
	Skills       *[]AgentSkill `json:"skills,omitempty"`
	// Over is the version this was written over, 0 for none: Tex refuses it
	// when someone saved another since. Nil goes over whatever is there.
	Over *int64 `json:"over,omitempty"`
}

// Empty is whether e changes nothing.
func (e SharedEdit) Empty() bool {
	return e.Instructions == nil && e.Notify == nil && e.Skills == nil
}

type projectShared struct {
	Shared   *SharedSettings `json:"shared"`
	Archived json.RawMessage `json:"archived"`
}

func (p projectShared) archived() bool {
	switch string(p.Archived) {
	case "", "null", "false":
		return false
	}
	return true
}

// ErrArchived is that the project is archived: its agents are stopped, and
// nothing changes it until it is brought back.
var ErrArchived = errors.New("the project is archived")

// GetShared is what the project, by id, gives its agents.
func (c *Client) GetShared(ctx context.Context, id string) (SharedSettings, error) {
	var p projectShared
	if err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(id), nil, &p); err != nil {
		return SharedSettings{}, err
	}
	if p.archived() {
		return SharedSettings{}, ErrArchived
	}
	if p.Shared == nil {
		return SharedSettings{}, nil
	}
	return *p.Shared, nil
}

// PutShared makes the change e and answers what the project gives now.
func (c *Client) PutShared(ctx context.Context, id string, e SharedEdit) (SharedSettings, error) {
	var p projectShared
	err := c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(id), map[string]SharedEdit{"shared": e}, &p)
	if err != nil {
		return SharedSettings{}, err
	}
	if p.Shared == nil {
		p.Shared = &SharedSettings{}
	}
	return *p.Shared, nil
}
