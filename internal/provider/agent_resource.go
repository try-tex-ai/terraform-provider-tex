package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

type agentResource struct {
	client *tex.Client
}

var (
	_ resource.ResourceWithConfigure      = &agentResource{}
	_ resource.ResourceWithImportState    = &agentResource{}
	_ resource.ResourceWithModifyPlan     = &agentResource{}
	_ resource.ResourceWithValidateConfig = &agentResource{}
)

func newAgentResource() resource.Resource { return &agentResource{} }

func (r *agentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_agent"
}

func (r *agentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	strs := func(desc string) schema.ListAttribute {
		return schema.ListAttribute{Description: desc, ElementType: types.StringType, Optional: true}
	}
	count := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Description: desc, Optional: true}
	}
	resp.Schema = schema.Schema{
		Description: "A Tex agent. Every apply that changes it is a new version in Tex.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "What names this agent and no other in the org, for a resource such as tex_tool_policy: its project's id, a full stop and its name, or its name alone for one made before Tex named agents inside their project.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description:   "The agent's name, kebab-case, with no project in it: two projects may each have an agent of one name. Changing it replaces the agent.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{nameAlone{}},
			},
			"instructions": schema.StringAttribute{
				Description: "The instructions text, usually file(\"...\").",
				Required:    true,
			},
			"model": schema.StringAttribute{Description: "The model the agent runs on.", Required: true},
			"harness": schema.StringAttribute{
				Description: "The harness that runs each turn, such as claude-code or codex. The model decides it, so leave it unset: Tex picks it, and the attribute holds Tex's choice.",
				Optional:    true,
				Computed:    true,
			},
			"knowledge_base": schema.StringAttribute{
				Description: "The agent's main tex_knowledge_base, which it reads and which learns from its runs, usually `tex_knowledge_base.<name>.name`. Tex refuses the apply if no such knowledge base exists.",
				Optional:    true,
			},
			"also_reads": schema.SetAttribute{
				Description: "Up to eight other knowledge bases the agent reads and never writes, usually `[tex_knowledge_base.<name>.name]`. What it learns from one can end up in its knowledge_base, which it needs to have. Unset, Tex keeps the ones the agent has, such as those picked in the console; an empty list is none. To delete a knowledge base listed here, first apply a list without it.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
			},
			"leaves_out": schema.SetAttribute{
				Description: "What this agent does without of the settings its project gives every agent, as tex_project_settings sets them: instructions, notify and skills. Unset, Tex keeps what the agent leaves out, such as what was picked in the console; an empty set is nothing, so it has them all.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Validators:  []validator.Set{oneOfSettings{}},
			},
			"allowed_message_senders": schema.ListAttribute{
				Description: "Who may message this agent besides its admins. Unset, everyone who has its project may, and no agent may; `member` says the same of people. An entry `agent:<name>` names an agent, which may give this one work with Tex's add_tasks tool, so a list of agents alone leaves its people to the admins: add `member` to keep them. An agent that asks for a report when the work ends must name, in its own list, the agent doing it. Tex refuses a role that the agent did not already name: give the project to the role in the console instead.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"project": schema.StringAttribute{
				Description: "The project the agent is in, by its name in Tex or its id. Unset, a new agent is in General, and the attribute holds the project the agent is in, or nothing for General. An agent stays in the project it was made in: Tex refuses a plan that names another. Agents give each other work only within a project. Tex refuses the apply if the org has no such project, or if the project does not have something the agent uses, which a resource such as tex_project_knowledge_base gives it.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{notEmpty{}},
			},
			"version": schema.Int64Attribute{
				Description: "The agent's version in Tex after the last apply or refresh.",
				Computed:    true,
			},
		},
		Blocks: map[string]schema.Block{
			"skill": skillBlock("A skill the agent's sessions can load: a SKILL.md, whose frontmatter names it and says when to use it, and the files beside it. " +
				"Each session lists every skill by name and description and reads one in full when it uses it. Skills are mounted read-only, so nothing a session runs can change them; " +
				"they change only with the agent, and each change is a new version. Tex refuses frontmatter keys it does not know, more than 20 skills, more than 50 files in one, and more than 1 MiB in all."),
			"trigger": schema.ListNestedBlock{
				Description: "What starts a session. Each block sets exactly one of schedule, feed, webhook, slack and mail; a webhook trigger may also set conversation.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"schedule": schema.StringAttribute{Description: "A five-field cron expression, UTC.", Optional: true},
						"feed":     schema.StringAttribute{Description: "A feed this Tex has, by name; the console's agent form lists them.", Optional: true},
						"webhook":  schema.StringAttribute{Description: "`<source>:<event>`, such as github:pull_request.", Optional: true},
						"conversation": schema.ListAttribute{
							Description: "A webhook trigger's conversation key: up to 4 JSON Pointers into the delivery's body, such as [\"/repository/id\", \"/issue/number\"]. A delivery whose values match an open conversation's joins its session instead of starting one; the conversation moves to a new session once that one has used its turn or token budget or was stopped. Unset: each delivery starts a session.",
							ElementType: types.StringType,
							Optional:    true,
							Validators:  []validator.List{pointerCount{}},
						},
						"slack": schema.StringAttribute{Description: "A Slack channel's id, such as C0123ABCD: a message there that mentions Tex's bot, at the top or in a thread, starts a session, which answers in that thread. Tex's Slack app must be added to the org and its bot invited to the channel.", Optional: true},
						"mail":  schema.StringAttribute{Description: "Who may start the agent by mail to its own address, `<agent>.<project>.<org>@` the deployment's agents' domain (an agent from before Tex named agents inside their project keeps `<agent>.<org>@`): * for anyone, @example.com for a domain, or one address, in lower case. A domain or an address counts only when the mail passes DMARC. A mail starts a session, and each reply in its thread joins it.", Optional: true},
					},
				},
			},
			"tools": schema.SingleNestedBlock{
				Description: "What the agent may use in its sandbox.",
				Attributes: map[string]schema.Attribute{
					"mcp": schema.ListNestedAttribute{
						Description: "The tools the agent uses, by name: a tex_tool, usually `tex_tool.<name>.name`, or an MCP server this deployment has.",
						Optional:    true,
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"server": schema.StringAttribute{Description: "The tool's name.", Required: true},
								"as": schema.StringAttribute{
									Description: "Whose account the tool's calls use: agent (the account connected for the agent's project on the tool's page in the console, which every run uses, whoever or whatever started it) or service (the tool's own credential, or none). Unset is service. A tool people sign in to takes agent.",
									Optional:    true,
									Validators:  []validator.String{actsAs{}},
								},
								"policies": schema.MapAttribute{
									Description: "The tool's functions this agent holds back, by function name: approve (a call waits for a person's approval in its session) or never (Tex refuses it). " +
										"Each function gets the stricter of this and the org's policy, which admins set on the tool's page in the console, so an agent makes a function stricter, never looser. " +
										"Tex refuses it while a CLI tool of the same service the agent has sends every request with its credential.",
									ElementType: types.StringType,
									Optional:    true,
									Validators:  []validator.Map{valuesOneOf(tex.ToolPolicies)},
								},
								"only": schema.SetAttribute{
									Description: "The only functions of the tool this agent may call, by name. Tex refuses it every other, those the tool adds later included. Unset, it may call every one. " +
										"An admin can also name the functions an agent may call on the tool's page in the console, and then it may call only those on both lists. " +
										"Those it may call still get their policies. Tex refuses it, as it does policies, while a CLI tool of the same service the agent has sends every request with its credential.",
									ElementType: types.StringType,
									Optional:    true,
									Validators:  []validator.Set{namesSome{}},
								},
							},
						},
					},
				},
			},
			"sandbox": schema.SingleNestedBlock{
				Description: "The container each session runs in, and what it may reach on the network.",
				Attributes: map[string]schema.Attribute{
					"image": schema.StringAttribute{Description: "Container image override.", Optional: true},
					"egress": strs("The hosts the sandbox may connect to through Tex's egress proxy, besides Tex: a hostname such as api.github.com, " +
						"or *. and a domain such as *.githubusercontent.com. Unset, it reaches Tex only."),
					"web_search": schema.BoolAttribute{
						Description: "The model provider's server-side web search. It runs at the provider, past the egress list, with a query the agent writes. Off when unset.",
						Optional:    true,
					},
					"web": schema.StringAttribute{
						Description: "How the agent reads web pages: allowlist, only the hosts in egress; open, also with Tex's web_fetch tool, which fetches outside the sandbox only URLs the session has already seen. allowlist when unset.",
						Optional:    true,
					},
				},
			},
			"budget": schema.SingleNestedBlock{
				Description: "The agent's limits.",
				Attributes: map[string]schema.Attribute{
					"tokens_per_session": count("Token limit per session."),
					"sessions_per_day":   count("Session limit per day."),
					"max_turns":          count("The turns a session takes before a person gives it more, and the model steps one turn may take. Unset, a session has no turn limit and one turn takes at most 200 steps; Codex has no limit on steps."),
					"dollars_per_day": schema.Float64Attribute{
						Description: "What the agent's sessions of the last 24 hours may cost together, in dollars to the cent, before its next tasks wait in its queue.",
						Optional:    true,
					},
				},
			},
			"queue": schema.SingleNestedBlock{
				Description: "How the agent's queue runs. Every start of an agent is a task in its queue: it starts at once when there is room, and waits its turn when there is not.",
				Attributes: map[string]schema.Attribute{
					"at_once":  count("How many of the agent's tasks run at once, at most 100. Unset: as many as the org's plan runs."),
					"attempts": count("How many times a task is tried when its run breaks after the model has answered, at most 5. Another try may repeat what the first did. Unset: once."),
					"events_wait": schema.StringAttribute{
						Description: "How long a webhook's event waits in the queue before Tex drops it, from 1m to 30d, such as 24h. Unset: 24h.",
						Optional:    true,
					},
				},
			},
			"notify": schema.SingleNestedBlock{
				Description: "Who Tex tells when one of the agent's sessions finishes, fails or needs someone, and the Slack channel its asks, held calls and chosen endings are posted to. Unset, Tex emails no one of them and posts nothing.",
				Blocks: map[string]schema.Block{
					"email": emailBlock(),
					"slack": schema.SingleNestedBlock{
						Description: "A Slack channel each of the agent's asks and held calls is posted to, in the workspace the org added Tex's Slack app to. A reply in the post's thread is the session's next message, and an approver allows or denies a held call with its buttons.",
						Attributes: with(slackAttributes(), map[string]schema.Attribute{
							"post_to": schema.MapNestedAttribute{
								Description: "Channels the agent may post to at any time with Tex's slack_post tool, as Tex's app, keyed by the name the agent calls each by: lowercase letters, digits, - and _, at most 40, and at most 20 channels. The agent picks among them and cannot post anywhere else. Tex's app must be in each channel. A reply in a post's thread is the session's next message.",
								Optional:    true,
								NestedObject: schema.NestedAttributeObject{
									Attributes: map[string]schema.Attribute{
										"channel": schema.StringAttribute{
											Description: "The channel's id, such as C0123ABCD.",
											Required:    true,
										},
										"about": schema.StringAttribute{
											Description: "What the channel is for, which the agent reads to choose it, such as \"production incidents\". At most 300 characters.",
											Required:    true,
										},
									},
								},
							},
						}),
					},
				},
			},
		},
	}
}

func (r *agentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *agentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var triggers types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("trigger"), &triggers)...)
	for i, t := range triggers.Elements() {
		obj, ok := t.(types.Object)
		if !ok {
			continue
		}
		set, known := 0, true
		for name, v := range obj.Attributes() {
			if name == "conversation" {
				continue
			}
			known = known && !v.IsUnknown()
			if !v.IsNull() {
				set++
			}
		}
		if known && set != 1 {
			resp.Diagnostics.AddAttributeError(path.Root("trigger").AtListIndex(i), "Invalid trigger",
				fmt.Sprintf("A trigger sets exactly one of schedule, feed, webhook, slack and mail; this one sets %d.", set))
		}
		attrs := obj.Attributes()
		if c, w := attrs["conversation"], attrs["webhook"]; c != nil && w != nil && !c.IsNull() && !c.IsUnknown() && w.IsNull() && !w.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("trigger").AtListIndex(i).AtName("conversation"), "Invalid trigger",
				"Only a webhook trigger has a conversation.")
		}
	}
	checkSkills(ctx, req.Config, &resp.Diagnostics)
	checkNotify(ctx, req.Config, &resp.Diagnostics)
}

func (r *agentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var m agentModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	spec := r.withToolsGlenHas(ctx, m.spec())
	var was agentModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	}
	if was.ID.ValueString() != "" && was.Name.Equal(m.Name) {
		spec.Agent = was.ID.ValueString()
	} else if id, err := agentID(ctx, r.client, m.Project.ValueString(), spec.Agent); err != nil {
		resp.Diagnostics.AddError("Looking for agent "+m.Name.ValueString(), glenMessage(err))
		return
	} else if id != "" { // Tex itself says that there is no such project
		spec.Agent = id
	}
	warnings, err := r.client.ValidateAgent(ctx, spec)
	if namesAlone(err) {
		// Apply says whether another agent has the name.
		if _, taken := r.client.GetAgent(ctx, m.Name.ValueString()); taken == nil {
			return
		}
		spec.Agent = m.Name.ValueString()
		warnings, err = r.client.ValidateAgent(ctx, spec)
	}
	if err != nil {
		resp.Diagnostics.AddError("Tex refused agent "+m.Name.ValueString(), glenMessage(err))
	}
	if req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	for _, w := range warnings {
		resp.Diagnostics.AddWarning(agentWarning(m.Name.ValueString(), w))
	}
}

// agentWarning is the title and text of what Tex warns of agent name, with how
// to give what its project, or the project's roles, lack.
func agentWarning(name, w string) (string, string) {
	if strings.HasPrefix(w, "project ") && strings.Contains(w, " does not have ") {
		w += "\n\nGive it with a resource such as tex_project_knowledge_base or tex_project_tool, and name that resource in the agent, so Terraform makes it first."
	}
	// It saves, and a plan that makes the tool too cannot tell.
	if strings.HasPrefix(w, "no role of project ") {
		w += "\n\nGive it with tex_role_tool."
	}
	return "Tex warns about agent " + name, w
}

// withToolsGlenHas leaves out of spec's tools.mcp each tool Tex has no
// record of, so a plan that creates a tex_tool and the agent that uses it
// passes. Tex checks those at apply, after Terraform has made the tool.
func (r *agentResource) withToolsGlenHas(ctx context.Context, spec tex.AgentSpec) tex.AgentSpec {
	has := []tex.McpUse{}
	for _, u := range spec.Tools.MCP {
		if _, err := r.client.GetTool(ctx, u.Server); !validToolName(u.Server) || !tex.IsNotFound(err) {
			has = append(has, u)
		}
	}
	spec.Tools.MCP = has
	return spec
}

func (r *agentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m agentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	name, project := m.Name.ValueString(), m.Project.ValueString()
	// A name that was not known at plan.
	if why := projectInName(name); why != "" {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "The project goes in project", why)
		return
	}
	id, err := agentID(ctx, r.client, project, name)
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+name, glenMessage(err))
		return
	}
	if id == "" {
		resp.Diagnostics.AddAttributeError(path.Root("project"), "No such project", fmt.Sprintf("the org has no project %q", project))
		return
	}
	if !r.free(ctx, id, name, &resp.Diagnostics) {
		return
	}
	m.ID = types.StringValue(id)
	r.put(ctx, m, true, &resp.State, &resp.Diagnostics)
}

func (r *agentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m agentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	if m.ID.ValueString() == "" {
		var was agentModel
		resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
		id, err := stateID(ctx, r.client, was.ID, was.Project, was.Name)
		if err != nil {
			resp.Diagnostics.AddError("Looking for agent "+m.Name.ValueString(), glenMessage(err))
			return
		}
		m.ID = types.StringValue(id)
	}
	there, err := liveAgent(ctx, r.client, m.ID.ValueString())
	if err == nil && !there {
		err = errors.New("it was deleted since the plan. Plan again, and Terraform makes it anew")
	}
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	r.put(ctx, m, false, &resp.State, &resp.Diagnostics)
}

// free says whether no agent has this id, and adds why not.
func (r *agentResource) free(ctx context.Context, id, name string, diags *diag.Diagnostics) bool {
	_, err := r.client.GetAgent(ctx, id)
	if tex.IsNotFound(err) {
		return true
	}
	if err != nil {
		diags.AddError("Reading agent "+name, glenMessage(err))
		return false
	}
	diags.AddError("Agent already exists",
		fmt.Sprintf("Tex already has an agent named %q. Import it with `terraform import <address> %s` to manage it here.", name, id))
	return false
}

func (r *agentResource) put(ctx context.Context, m agentModel, creates bool, state *tfsdk.State, diags *diag.Diagnostics) {
	a, err := r.client.PutAgentAt(ctx, m.ID.ValueString(), m.spec())
	if name := m.Name.ValueString(); creates && namesAlone(err) {
		if !r.free(ctx, name, name, diags) {
			return
		}
		m.ID = m.Name
		a, err = r.client.PutAgentAt(ctx, name, m.spec())
	}
	if err != nil {
		diags.AddError("Writing agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	m.Version = types.Int64Value(a.Version)
	m.Harness = types.StringValue(a.Spec.Harness)
	if m.AlsoReads.IsUnknown() {
		m.AlsoReads = namesSet(a.Spec.AlsoReads)
	}
	if m.LeavesOut.IsUnknown() {
		m.LeavesOut = namesSet(a.Spec.LeavesOut)
	}
	if m.Project.IsNull() || m.Project.IsUnknown() {
		m.Project = projectOf(a.Spec)
	}
	if len(a.Warnings) > 0 {
		said := make([]string, len(a.Warnings))
		for i, w := range a.Warnings {
			_, said[i] = agentWarning(m.Name.ValueString(), w)
		}
		diags.AddWarning("Tex saved agent "+m.Name.ValueString()+", and says", strings.Join(said, "\n\n"))
	}
	diags.Append(state.Set(ctx, m)...)
}

func (r *agentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m agentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := stateID(ctx, r.client, m.ID, m.Project, m.Name)
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	there, err := liveAgent(ctx, r.client, id)
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	if !there {
		resp.State.RemoveResource(ctx)
		return
	}
	a, err := r.client.GetAgent(ctx, id)
	if tex.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	now := m.refreshed(a)
	now.Project, err = r.project(ctx, m.Project, a.Spec)
	if err != nil {
		resp.Diagnostics.AddError("Reading the project of agent "+m.Name.ValueString(), glenMessage(err))
		return
	}
	now.ID = types.StringValue(id)
	resp.Diagnostics.Append(resp.State.Set(ctx, now)...)
}

// project is what the state says of the project Tex answered in spec: was,
// as written, while it names that project, and else the project Tex named.
// Tex answers a project's name, and none for General, so an id and
// General's own name are looked up. While the org's captains are off Tex
// finds no project, and was stays: it cannot be told from another.
func (r *agentResource) project(ctx context.Context, was types.String, spec tex.AgentSpec) (types.String, error) {
	written, now := was.ValueString(), projectOf(spec)
	if written == "" {
		return now, nil
	}
	id, name := written, spec.Project
	if name == "" {
		now = types.StringValue(tex.General)
		id, name = tex.General, written
	}
	if strings.EqualFold(written, now.ValueString()) {
		return was, nil
	}
	if byID := strings.HasPrefix(written, "proj_"); byID != (id == written) {
		return now, nil
	}
	p, err := r.client.GetProject(ctx, id)
	switch {
	case tex.IsNotFound(err):
		return was, nil
	case err != nil:
		return was, err
	case strings.EqualFold(p.Name, name):
		return was, nil
	}
	return now, nil
}

func (r *agentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name, id, project types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("project"), &project)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	at, err := stateID(ctx, r.client, id, project, name)
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+name.ValueString(), glenMessage(err))
		return
	}
	there, err := liveAgent(ctx, r.client, at)
	if err == nil && there {
		err = r.client.DeleteAgent(ctx, at)
	}
	if err != nil && !tex.IsNotFound(err) {
		resp.Diagnostics.AddError("Deleting agent "+name.ValueString(), glenMessage(err))
	}
}

// ImportState takes an agent's id, its project and name as project/name, or
// for one of General's its name.
func (r *agentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := meantID(ctx, r.client, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Looking for agent "+req.ID, glenMessage(err))
		return
	}
	name := id[strings.LastIndex(id, ".")+1:]
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// namesSome checks that a set is left out or names something.
type namesSome struct{}

func (namesSome) Description(context.Context) string { return "left out, or names at least one" }

func (v namesSome) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (namesSome) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if s := req.ConfigValue; !s.IsNull() && !s.IsUnknown() && len(s.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Names nothing",
			"An empty list would let the agent call nothing of the tool. Name the functions it may call, or leave the tool out.")
	}
}

// valuesOneOf checks that each value of a map of strings is one of
// allowed. Unknown values are left to Tex at apply.
func valuesOneOf(allowed []string) validator.Map {
	return valuesOneOfValidator{allowed}
}

type valuesOneOfValidator struct{ allowed []string }

func (v valuesOneOfValidator) Description(context.Context) string {
	return "each value is one of " + strings.Join(v.allowed, ", ")
}

func (v valuesOneOfValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v valuesOneOfValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		if !slices.Contains(v.allowed, s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(k), "Invalid value",
				fmt.Sprintf("%s is %q, which is not one of %s: an agent makes a function stricter than the org's policy, never looser.", k, s.ValueString(), strings.Join(v.allowed, ", ")))
		}
	}
}

// actsAs checks a tool's as: agent or service. An agent always uses a
// tool with its own account, so user, which Tex once took, is refused
// with what to write instead.
type actsAs struct{}

func (actsAs) Description(context.Context) string { return "agent or service" }

func (v actsAs) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (actsAs) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	switch v := req.ConfigValue.ValueString(); v {
	case "agent", "service":
	case "user":
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			`as is "user", but an agent always uses a tool with its own account, whoever sent the message: write as = "agent", and an admin connects an account for the agent on the tool's page in the console.`)
	default:
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("as is %q, which is not agent or service.", v))
	}
}

// notEmpty refuses "", which Tex would take for unset and not read back: a
// diff on every plan.
type notEmpty struct{}

func (notEmpty) Description(context.Context) string { return "not empty" }

func (v notEmpty) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (notEmpty) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && req.ConfigValue.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Empty value", "This is empty. Leave it out, or set it to null, for none.")
	}
}

// oneOfSettings checks that leaves_out names what a project gives its agents.
type oneOfSettings struct{}

func (oneOfSettings) Description(context.Context) string {
	return "each is one of " + strings.Join(tex.SharedSettingNames, ", ")
}

func (v oneOfSettings) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (oneOfSettings) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if ok && !s.IsNull() && !s.IsUnknown() && !slices.Contains(tex.SharedSettingNames, s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
				fmt.Sprintf("%q is not one of %s.", s.ValueString(), strings.Join(tex.SharedSettingNames, ", ")))
		}
	}
}

// pointerCount checks that a conversation key names 1 to 4 pointers, as
// Tex takes: an empty list would read back from Tex as none, a diff on
// every plan.
type pointerCount struct{}

func (pointerCount) Description(context.Context) string { return "1 to 4 JSON Pointers" }

func (v pointerCount) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (pointerCount) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := len(req.ConfigValue.Elements()); n < 1 || n > 4 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid conversation",
			fmt.Sprintf("A conversation names 1 to 4 JSON Pointers into the delivery's body; this one names %d. Leave it out for a session per delivery.", n))
	}
}

// eachOnceOf checks that a list of strings names only allowed values, each
// at most once. Unknown items are left to Tex at apply.
func eachOnceOf(allowed []string) validator.List {
	return eachOnceOfValidator{allowed}
}

type eachOnceOfValidator struct{ allowed []string }

func (v eachOnceOfValidator) Description(context.Context) string {
	return "each item is one of " + strings.Join(v.allowed, ", ") + ", named at most once"
}

func (v eachOnceOfValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v eachOnceOfValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	var seen []string
	for i, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		at := req.Path.AtListIndex(i)
		switch item := s.ValueString(); {
		case !slices.Contains(v.allowed, item):
			resp.Diagnostics.AddAttributeError(at, "Invalid value",
				fmt.Sprintf("%q is not one of %s.", item, strings.Join(v.allowed, ", ")))
		case slices.Contains(seen, item):
			resp.Diagnostics.AddAttributeError(at, "Duplicate value", fmt.Sprintf("%s is named twice.", item))
		default:
			seen = append(seen, item)
		}
	}
}
