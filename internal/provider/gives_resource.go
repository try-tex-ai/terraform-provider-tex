package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// thing is what one of these resources gives: the attribute that names it, its
// kind in Tex, and what Tex's name for it starts with before that.
type thing struct {
	attribute string
	kind      string
	prefix    string
	words     string
	about     string
	// What a name of it looks like, where Tex has fixed ones.
	shape *regexp.Regexp
	like  string
}

var (
	aKnowledgeBase = thing{attribute: "knowledge_base", kind: tex.KindKnowledgeBase, words: "knowledge base",
		about: "The knowledge base, usually `tex_knowledge_base.<name>.name`."}
	aTool = thing{attribute: "tool", kind: tex.KindTool, words: "tool",
		about: "The tool, usually `tex_tool.<name>.name`."}
	aFeed = thing{attribute: "feed", kind: tex.KindSource, prefix: tex.FeedSource, words: "feed",
		about: "The feed, usually `tex_feed.<name>.name`."}
	aSource = thing{attribute: "source", kind: tex.KindSource, words: "source of events",
		about: "The source of events: `github`, `stripe`, `hook` for the signed webhook, or `mail`.",
		shape: regexp.MustCompile(`^(github|stripe|hook|mail)$`), like: "github, stripe, hook or mail"}
	aSlackChannel = thing{attribute: "channel", kind: tex.KindSlackChannel, words: "Slack channel",
		about: "The Slack channel's id, such as `C0123ABCD`, not its name.",
		shape: regexp.MustCompile(`^[CG][A-Z0-9]{8,19}$`), like: "a channel's id, such as C0123ABCD"}
)

// inUseWait is how long a gift that an agent still uses waits to be taken: one
// apply may take it out of the agent and delete the gift, and Terraform does
// the two in no order.
var inUseWait = 20 * time.Second

// givesResource gives one thing to one project, or to one role.
type givesResource struct {
	client *tex.Client
	thing  thing
	// project or role.
	to          string
	description string
}

var (
	_ resource.ResourceWithConfigure      = &givesResource{}
	_ resource.ResourceWithImportState    = &givesResource{}
	_ resource.ResourceWithModifyPlan     = &givesResource{}
	_ resource.ResourceWithValidateConfig = &givesResource{}
)

const (
	toProject = "project"
	toRole    = "role"
)

func givesProject(t thing, description string) func() resource.Resource {
	return func() resource.Resource {
		return &givesResource{thing: t, to: toProject, description: description + " Once an org has project access, an agent uses only what its project has. Destroying this takes it from the project, which Tex refuses while an agent there uses it. Set `lifecycle { create_before_destroy = true }` when agents name it, so that they move to another before this one goes."}
	}
}

func givesRole(t thing, description string) func() resource.Resource {
	return func() resource.Resource {
		return &givesResource{thing: t, to: toRole, description: description + " A project can be given it once one of the roles that have the project has it. Needs project access, which Tex turns on for the org. Destroying this takes it from the role."}
	}
}

// gives is every one of them.
var gives = []func() resource.Resource{
	givesProject(aKnowledgeBase, "Gives a project a knowledge base, which its agents can then read."),
	givesProject(aTool, "Gives a project a tool, which its agents can then use. One of the roles that have the project must have the tool first: see `tex_role_tool`."),
	givesProject(aFeed, "Gives a project a feed, whose entries can then start its agents. One of the roles that have the project must have the feed first: see `tex_role_feed`."),
	givesProject(aSource, "Gives a project a source of events other than a feed, which can then start its agents. One of the roles that have the project must have it first: see `tex_role_source`."),
	givesProject(aSlackChannel, "Gives a project a Slack channel, where its agents can then be mentioned and post. One of the roles that have the project must have the channel first: see `tex_role_slack_channel`."),
	givesRole(aTool, "Gives a role a tool."),
	givesRole(aFeed, "Gives a role a feed."),
	givesRole(aSource, "Gives a role a source of events other than a feed."),
	givesRole(aSlackChannel, "Gives a role a Slack channel."),
}

func (r *givesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = strings.Replace(r.typeName(), "tex", req.ProviderTypeName, 1)
}

func (r *givesResource) typeName() string {
	name := r.thing.attribute
	if name == "channel" {
		name = "slack_channel"
	}
	return "tex_" + r.to + "_" + name
}

func (r *givesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaced := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	all := map[string]schema.Attribute{
		r.thing.attribute: schema.StringAttribute{Description: r.thing.about, Required: true, PlanModifiers: replaced},
	}
	switch r.to {
	case toProject:
		all["project"] = schema.StringAttribute{
			Description: "The project, by its name in Tex or its id; `general` is the one every org starts with. An id outlives a new name.",
			Required:    true,
		}
		all["project_id"] = schema.StringAttribute{
			Description:   "The project's id.",
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	case toRole:
		all["role"] = schema.StringAttribute{
			Description:   "The role, usually `tex_role.<name>.name`. `member` is everyone in the org.",
			Required:      true,
			PlanModifiers: replaced,
		}
	}
	resp.Schema = schema.Schema{Description: r.description, Attributes: all}
}

func (r *givesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *givesResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var name types.String
	at := path.Root(r.thing.attribute)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, at, &name)...)
	if name.IsNull() || name.IsUnknown() || r.thing.shape == nil || r.thing.shape.MatchString(name.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(at, "Not a "+r.thing.words, fmt.Sprintf("%q is not one: write %s.", name.ValueString(), r.thing.like))
}

// ModifyPlan replaces the gift when project names another project, and not when
// it names the same one in another way.
func (r *givesResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.to != toProject {
		return
	}
	anotherProject(ctx, r.client, req, resp)
}

// given is what the resource gives, and to which.
type given struct {
	// The project or role as the configuration names it, and as Tex does.
	named, to string
	// The thing as the configuration names it.
	name string
}

func (r *givesResource) read(ctx context.Context, get func(context.Context, path.Path, any) diag.Diagnostics, diags *diag.Diagnostics) given {
	var named, name, id types.String
	diags.Append(get(ctx, path.Root(r.to), &named)...)
	diags.Append(get(ctx, path.Root(r.thing.attribute), &name)...)
	to := named
	if r.to == toProject {
		diags.Append(get(ctx, path.Root("project_id"), &id)...)
		to = id
	}
	return given{named: named.ValueString(), to: to.ValueString(), name: name.ValueString()}
}

func (r *givesResource) write(ctx context.Context, g given, set func(context.Context, path.Path, any) diag.Diagnostics, diags *diag.Diagnostics) {
	diags.Append(set(ctx, path.Root(r.to), g.named)...)
	diags.Append(set(ctx, path.Root(r.thing.attribute), g.name)...)
	if r.to == toProject {
		diags.Append(set(ctx, path.Root("project_id"), g.to)...)
	}
}

func (r *givesResource) words(g given) string {
	return fmt.Sprintf("%s %s %s %s", r.thing.words, g.name, map[string]string{toProject: "and project", toRole: "and role"}[r.to], g.named)
}

// has is whether the project or role has the thing now, and whether the project
// has every one of its kind. One that is gone, or a thing that is, has not.
func (r *givesResource) has(ctx context.Context, g given) (has, every bool, err error) {
	name := r.thing.prefix + g.name
	if r.to == toRole {
		roles, err := r.client.RolesWith(ctx, r.thing.kind, name)
		if tex.IsNotFound(err) {
			return false, false, nil
		}
		return slices.Contains(roles, g.to), false, err
	}
	uses, err := r.client.GetProjectUses(ctx, g.to)
	if tex.IsNotFound(err) {
		return false, false, nil
	}
	its := uses.Of(r.thing.kind)
	live := uses.Archived == nil
	return live && its.Has(name), live && its.All, err
}

// Create gives it. One that is there already, as what Tex gave each project
// when access came on, is this resource's from now on.
func (r *givesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	g := r.read(ctx, req.Plan.GetAttribute, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	name, give := r.thing.prefix+g.name, r.client.GiveRole
	if r.to == toProject {
		id, ok := findProject(ctx, r.client, g.named, &resp.Diagnostics)
		if !ok {
			return
		}
		g.to, give = id, r.client.GiveProject
	}
	if err := give(ctx, g.to, r.thing.kind, name); err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Giving %s %s the %s %s", r.to, g.named, r.thing.words, g.name), glenMessage(err))
		return
	}
	r.write(ctx, g, resp.State.SetAttribute, &resp.Diagnostics)
}

func (r *givesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	g := r.read(ctx, req.State.GetAttribute, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	has, _, err := r.has(ctx, g)
	if err != nil {
		resp.Diagnostics.AddError("Reading the "+r.words(g), glenMessage(err))
		return
	}
	if !has {
		resp.State.RemoveResource(ctx)
	}
}

// Update is only of project, when it names the same project in another way.
func (r *givesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	g := r.read(ctx, req.Plan.GetAttribute, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		r.write(ctx, g, resp.State.SetAttribute, &resp.Diagnostics)
	}
}

func (r *givesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	g := r.read(ctx, req.State.GetAttribute, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	take := r.client.TakeFromRole
	if r.to == toProject {
		take = r.client.TakeFromProject
	}
	err := take(ctx, g.to, r.thing.kind, r.thing.prefix+g.name)
	for end := time.Now().Add(inUseWait); tex.HasStatus(err, http.StatusConflict); {
		// An archived project runs nothing and takes no change.
		has, every, asked := r.has(ctx, g)
		if asked == nil && !has {
			return
		}
		if every {
			resp.Diagnostics.AddWarning(fmt.Sprintf("Project %s keeps the %s %s", g.named, r.thing.words, g.name),
				"It has every one, so Terraform cannot take one away. It is no longer in Terraform's state.")
			return
		}
		if !time.Now().Before(end) {
			break
		}
		select {
		case <-ctx.Done():
			resp.Diagnostics.AddError("Taking the "+r.words(g), ctx.Err().Error())
			return
		case <-time.After(inUseWait / 20):
		}
		err = take(ctx, g.to, r.thing.kind, r.thing.prefix+g.name)
	}
	if err == nil || tex.IsNotFound(err) {
		return
	}
	title := fmt.Sprintf("Taking the %s %s from %s %s", r.thing.words, g.name, r.to, g.named)
	if r.to == toProject && tex.HasStatus(err, http.StatusConflict) {
		title = fmt.Sprintf("Agents of project %s still use the %s %s", g.named, r.thing.words, g.name)
	}
	why := glenMessage(err)
	if r.to == toProject && tex.HasStatus(err, http.StatusConflict) {
		why += fmt.Sprintf("\n\nIf this apply gives them another %s instead, set lifecycle { create_before_destroy = true } on %s, so they move to the new one before this one goes.", r.thing.words, r.typeName())
	}
	resp.Diagnostics.AddError(title, why)
}

// ImportState takes <project or role>/<thing>, such as Security/runbooks.
func (r *givesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// A project's name may hold a slash, and no thing's does.
	at := strings.LastIndex(req.ID, "/")
	ok := at > 0
	named, name := req.ID[:max(at, 0)], req.ID[at+1:]
	if !ok || named == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("%q is not <%s>/<%s>.", req.ID, r.to, r.thing.attribute))
		return
	}
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	g := given{named: named, to: named, name: name}
	if r.to == toProject {
		if g.to, ok = findProject(ctx, r.client, named, &resp.Diagnostics); !ok {
			return
		}
	}
	r.write(ctx, g, resp.State.SetAttribute, &resp.Diagnostics)
}
