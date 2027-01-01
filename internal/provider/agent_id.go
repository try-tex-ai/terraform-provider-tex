package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// An agent's name is one agent's in its project, and a request that gives a
// name alone reaches General's. So the provider finds, changes and deletes an
// agent by its id: its project's id, a full stop and its name, or the name
// alone for one made before Tex named agents inside their project.

// agentID is the id of project's agent name, there or not yet. It is "" when
// the org has no such project.
func agentID(ctx context.Context, c *tex.Client, project, name string) (string, error) {
	at := tex.General
	if project != "" && !strings.EqualFold(project, tex.General) {
		all, err := c.Projects(ctx)
		if err != nil {
			return "", err
		}
		at = ""
		for _, p := range all {
			if p.ID == project || strings.EqualFold(p.Name, project) {
				at = p.ID
			}
		}
		if at == "" {
			return "", nil
		}
	}
	all, err := c.Agents(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range all {
		if a.Agent == name && a.Project == at {
			return a.ID, nil
		}
	}
	return at + "." + name, nil
}

// liveAgent says whether the agent of this very id is there. Asked for an id
// that is a name alone, Tex would answer with General's agent of that name.
func liveAgent(ctx context.Context, c *tex.Client, id string) (bool, error) {
	all, err := c.Agents(ctx)
	if err != nil {
		return false, err
	}
	for _, a := range all {
		if a.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// stateID is the id of the agent a state holds. A state that an earlier version
// of the provider wrote has none, so the agent is looked for in its project.
func stateID(ctx context.Context, c *tex.Client, id, project, name types.String) (string, error) {
	if at := id.ValueString(); at != "" {
		return at, nil
	}
	in, called := project.ValueString(), name.ValueString()
	// Right after it made one, 0.9 kept a name that holds its project.
	if i := strings.LastIndexAny(called, "./"); i >= 0 {
		in, called = called[:i], called[i+1:]
	}
	at, err := agentID(ctx, c, in, called)
	if err != nil || at != "" {
		return at, err
	}
	// The project has another name now. 0.9 knew its agents by name alone, which
	// is the id of the one it made there.
	all, err := c.Agents(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range all {
		if a.ID == called && a.Project != tex.General {
			return a.ID, nil
		}
	}
	return "", fmt.Errorf("the state says that agent %s is in project %q, and Tex lists no such project. If it is archived, bring it back; if the agent is gone, take it out of the state with terraform state rm", called, in)
}

// meantID is the id of the agent that said names, as a person writes one: its
// id, project/name, or the name alone of one of General's.
func meantID(ctx context.Context, c *tex.Client, said string) (string, error) {
	if i := strings.LastIndex(said, "/"); i >= 0 {
		id, err := agentID(ctx, c, said[:i], said[i+1:])
		if err == nil && id == "" {
			err = fmt.Errorf("the org has no project %q", said[:i])
		}
		return id, err
	}
	if strings.Contains(said, ".") {
		return said, nil
	}
	return agentID(ctx, c, tex.General, said)
}

// namesAlone says whether err is of a Tex that does not name new agents inside
// their project. It refuses to make one at an id that says its project, and
// takes its name alone, which is then one agent's in the whole org.
func namesAlone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "that project has no agent ")
}

// nameAlone refuses an agent's name that holds its project too, as an address
// in Tex's API does. Tex would make that agent and answer with its name alone,
// which is another agent's.
type nameAlone struct{}

func (nameAlone) Description(context.Context) string { return "a name with no project in it" }

func (v nameAlone) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (nameAlone) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if why := projectInName(req.ConfigValue.ValueString()); why != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "The project goes in project", why)
	}
}

// projectInName is what is wrong with a name that holds a project, or "".
func projectInName(name string) string {
	i := strings.LastIndexAny(name, "./")
	if i < 0 {
		return ""
	}
	return fmt.Sprintf("name is %q, and a name has no / or full stop. Write name = %q and project = %q.", name, name[i+1:], name[:i])
}
