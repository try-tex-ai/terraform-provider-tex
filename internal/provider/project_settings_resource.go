package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// projectSettingsModel holds each setting null or empty when the
// configuration leaves it out, and then this resource does not manage it.
type projectSettingsModel struct {
	Project      types.String        `tfsdk:"project"`
	ID           types.String        `tfsdk:"project_id"`
	Instructions types.String        `tfsdk:"instructions"`
	Notify       *projectNotifyModel `tfsdk:"notify"`
	Skill        []skillModel        `tfsdk:"skill"`
}

// projectNotifyModel is an agent's notify without post_to, whose channels are
// each agent's own.
type projectNotifyModel struct {
	Email *emailNotifyModel  `tfsdk:"email"`
	Slack *projectSlackModel `tfsdk:"slack"`
}

type projectSlackModel struct {
	Channel types.String `tfsdk:"channel"`
	On      []string     `tfsdk:"on"`
}

func (m *projectNotifyModel) spec() *tex.Notify {
	if m == nil {
		return nil
	}
	n := &notifyModel{Email: m.Email}
	if m.Slack != nil {
		n.Slack = &slackNotifyModel{Channel: m.Slack.Channel, On: m.Slack.On}
	}
	return n.spec()
}

func canonicalProjectNotify(n *tex.Notify) *projectNotifyModel {
	all := canonicalNotify(n)
	if all == nil {
		return nil
	}
	m := &projectNotifyModel{Email: all.Email}
	if all.Slack != nil {
		m.Slack = &projectSlackModel{Channel: all.Slack.Channel, On: all.Slack.On}
	}
	return m
}

// manages is which settings m has.
func (m projectSettingsModel) manages() map[string]bool {
	return map[string]bool{
		tex.SharedInstructions: !m.Instructions.IsNull(),
		tex.SharedNotify:       m.Notify != nil,
		tex.SharedSkills:       len(m.Skill) > 0,
	}
}

// edit sets what m has, and takes off what was had that m has no more.
func (m projectSettingsModel) edit(was projectSettingsModel) tex.SharedEdit {
	now, had := m.manages(), was.manages()
	either := func(name string) bool { return now[name] || had[name] }
	var e tex.SharedEdit
	if either(tex.SharedInstructions) {
		text := m.Instructions.ValueString()
		e.Instructions = &text
	}
	if either(tex.SharedNotify) {
		if e.Notify = m.Notify.spec(); e.Notify == nil {
			e.Notify = &tex.Notify{}
		}
	}
	if either(tex.SharedSkills) {
		skills := skillSpecs(m.Skill)
		if skills == nil {
			skills = []tex.AgentSkill{}
		}
		e.Skills = &skills
	}
	return e
}

// has is which settings s has.
func has(s tex.SharedSettings) map[string]bool {
	return map[string]bool{
		tex.SharedInstructions: s.Instructions != "",
		tex.SharedNotify:       canonicalNotify(s.Notify) != nil,
		tex.SharedSkills:       len(s.Skills) > 0,
	}
}

// refreshed is m with what Tex has of the settings it manages, each as it was
// written while Tex holds the same.
func (m projectSettingsModel) refreshed(s tex.SharedSettings) projectSettingsModel {
	its := m.manages()
	if its[tex.SharedInstructions] && strings.TrimSpace(m.Instructions.ValueString()) != s.Instructions {
		m.Instructions = types.StringNull()
		if s.Instructions != "" {
			m.Instructions = types.StringValue(s.Instructions)
		}
	}
	if its[tex.SharedNotify] && (s.Notify == nil || !m.Notify.spec().Equal(*s.Notify)) {
		m.Notify = canonicalProjectNotify(s.Notify)
	}
	wrote, holds := tex.AgentSpec{Skills: skillSpecs(m.Skill)}, tex.AgentSpec{Skills: s.Skills}
	if its[tex.SharedSkills] && !wrote.Equal(holds) {
		m.Skill = canonicalSkills(s.Skills)
	}
	return m
}

type projectSettingsResource struct {
	client *tex.Client
}

var (
	_ resource.ResourceWithConfigure      = &projectSettingsResource{}
	_ resource.ResourceWithImportState    = &projectSettingsResource{}
	_ resource.ResourceWithModifyPlan     = &projectSettingsResource{}
	_ resource.ResourceWithValidateConfig = &projectSettingsResource{}
)

func newProjectSettingsResource() resource.Resource { return &projectSettingsResource{} }

func (r *projectSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_settings"
}

func (r *projectSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "What a project gives every agent in it: instructions, who hears about runs, and skills. Each agent has them beside its own, unless its `leaves_out` names them, and an agent made later has them too. This manages only the settings written here: one left out stays as it is in Tex, where the console may set it, and one taken out of the configuration is taken off the project. The project itself is made in Tex. Destroying this takes off the settings it has. An import takes every setting the project has, and the next apply takes off those not written here.",
		Attributes: map[string]schema.Attribute{
			"project": schema.StringAttribute{
				Description: "The project, by its name in Tex or its id; `general` is the one every org starts with. Naming another project takes the settings off the old one and gives them to the new one. An id outlives a new name.",
				Required:    true,
			},
			"project_id": schema.StringAttribute{
				Description:   "The project's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"instructions": schema.StringAttribute{
				Description: "What every agent reads before its own instructions, which win where the two disagree: text, or `file(\"${path.module}/project.md\")`. At most 20,000 bytes.",
				Optional:    true,
			},
		},
		Blocks: map[string]schema.Block{
			"skill": skillBlock("A skill that every agent has beside its own: a SKILL.md, whose frontmatter names it and says when to use it, and the files beside it. " +
				"An agent's own skill of the same name takes its place. These blocks are all the skills the project gives. Tex refuses them when an agent would then have more than 20 skills, or more than 1 MiB of them."),
			"notify": schema.SingleNestedBlock{
				Description: "Who hears when any of the agents' sessions finishes, fails or needs someone, beside whom each agent tells. It needs an email or a slack block, or both.",
				Blocks: map[string]schema.Block{
					"email": emailBlock(),
					"slack": schema.SingleNestedBlock{
						Description: "A Slack channel that the agents' runs post to, in the workspace the org added Tex's Slack app to. The project must have the channel, which tex_project_slack_channel gives it. The channels an agent may post to at any time stay each agent's own, in its notify.slack.post_to.",
						Attributes:  slackAttributes(),
					},
				},
			},
		},
	}
}

func (r *projectSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *projectSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	diags := &resp.Diagnostics
	checkSkills(ctx, req.Config, diags)
	checkNotify(ctx, req.Config, diags)
	var text types.String
	var notify types.Object
	var skills types.List
	diags.Append(req.Config.GetAttribute(ctx, path.Root("instructions"), &text)...)
	diags.Append(req.Config.GetAttribute(ctx, path.Root("notify"), &notify)...)
	diags.Append(req.Config.GetAttribute(ctx, path.Root("skill"), &skills)...)
	if diags.HasError() {
		return
	}
	if req.Config.Raw.IsFullyKnown() {
		var m projectSettingsModel
		diags.Append(req.Config.Get(ctx, &m)...)
		m.sayNothing(diags)
	}
	if text.IsNull() && notify.IsNull() && !skills.IsUnknown() && len(skills.Elements()) == 0 {
		diags.AddError("Nothing to set", "A tex_project_settings has at least one of instructions, notify and skill.")
	}
}

// ModifyPlan replaces the resource when project names another project, and not
// when it names the same one in another way: by its id, or by a new name.
func (r *projectSettingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	anotherProject(ctx, r.client, req, resp)
	if resp.Diagnostics.HasError() || r.client == nil || req.Plan.Raw.IsNull() || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var m, was projectSettingsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !req.State.Raw.IsNull() && len(resp.RequiresReplace) == 0 {
		resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	// A move to another project takes the settings off the first before it finds
	// what the second has, so that is said here. What cannot be read now, the
	// apply says.
	id := was.ID.ValueString()
	if id == "" {
		var unsaid diag.Diagnostics
		id, _ = findProject(ctx, r.client, m.Project.ValueString(), &unsaid)
	}
	if id == "" {
		return
	}
	if now, err := r.client.GetShared(ctx, id); err == nil {
		m.taken(was, now, &resp.Diagnostics)
	}
}

func (r *projectSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m projectSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	named := m.Project.ValueString()
	id, ok := findProject(ctx, r.client, named, &resp.Diagnostics)
	if !ok {
		return
	}
	m.ID = types.StringValue(id)
	r.save(ctx, m, projectSettingsModel{}, &resp.State, &resp.Diagnostics)
}

func (r *projectSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was projectSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	r.save(ctx, m, was, &resp.State, &resp.Diagnostics)
}

// taken says which settings the project has `now` that m would be the first to
// manage, in place of was, and with another value: someone else set them.
func (m projectSettingsModel) taken(was projectSettingsModel, now tex.SharedSettings, diags *diag.Diagnostics) {
	wants, had, set := m.manages(), was.manages(), has(now)
	held := m.refreshed(now)
	same := map[string]bool{
		tex.SharedInstructions: held.Instructions.Equal(m.Instructions),
		tex.SharedNotify:       held.Notify == m.Notify,
		tex.SharedSkills:       tex.AgentSpec{Skills: skillSpecs(held.Skill)}.Equal(tex.AgentSpec{Skills: skillSpecs(m.Skill)}),
	}
	named := m.Project.ValueString()
	for _, name := range tex.SharedSettingNames {
		if wants[name] && !had[name] && set[name] && !same[name] {
			diags.AddError("The project has this setting already",
				fmt.Sprintf("Project %s gives its agents other %s already. Take them off in the project's settings first, or manage them from here: put each setting the project has in the configuration, then `terraform import <address> '%s'`, after `terraform state rm <address>` when this resource is in the state. An import takes them all, and the next apply takes off those not written.", named, name, named))
		}
	}
}

// sayNothing says what m holds that Tex would keep as nothing, which a value
// unknown until the apply may turn out to be.
func (m projectSettingsModel) sayNothing(diags *diag.Diagnostics) {
	if !m.Instructions.IsNull() && strings.TrimSpace(m.Instructions.ValueString()) == "" {
		diags.AddAttributeError(path.Root("instructions"), "Empty instructions", "These say nothing. Leave instructions out to give the agents none.")
	}
	if n := m.Notify; n != nil {
		if n.Email == nil && n.Slack == nil {
			diags.AddAttributeError(path.Root("notify"), "Empty notify", "This tells no one. Give it an email or a slack block, or leave notify out.")
		}
		if n.Email != nil && len(n.Email.To) == 0 {
			diags.AddAttributeError(path.Root("notify").AtName("email").AtName("to"), "Empty notify.email.to", "This mails no one. Name the org members to mail, or leave the email block out.")
		}
		if n.Slack != nil && n.Slack.Channel.ValueString() == "" {
			diags.AddAttributeError(path.Root("notify").AtName("slack").AtName("channel"), "Missing notify.slack.channel", "A slack block names the channel's id in channel.")
		}
	}
}

// save makes what the project gives its agents m, which was `was` here, over
// the version it has just read. Another save at the same time, as of a second
// resource of the project, has it read again.
func (r *projectSettingsResource) save(ctx context.Context, m, was projectSettingsModel, state *tfsdk.State, diags *diag.Diagnostics) {
	m.sayNothing(diags)
	if diags.HasError() {
		return
	}
	id, named := m.ID.ValueString(), m.Project.ValueString()
	var got tex.SharedSettings
	var last int64
	for try := 0; ; try++ {
		now, err := r.client.GetShared(ctx, id)
		if err != nil {
			diags.AddError("Reading the settings of project "+named, glenMessage(err))
			return
		}
		m.taken(was, now, diags)
		if diags.HasError() {
			return
		}
		edit := m.edit(was)
		edit.Over = &now.Version
		refused := (*tex.Error)(nil)
		if got, err = r.client.PutShared(ctx, id, edit); err == nil {
			break
		}
		since := errors.As(err, &refused) && refused.Status == http.StatusConflict
		// The same version as before: the conflict is over something else.
		if !since || try > 0 && now.Version == last || try == 9 {
			diags.AddError("Setting what project "+named+" gives its agents", glenMessage(err))
			return
		}
		last = now.Version
	}
	// What was saved is in the state, whatever is said of it.
	held := has(got)
	for name, wants := range m.manages() {
		if wants && !held[name] {
			diags.AddError("Tex did not keep the project's "+name, "The Tex at the provider's url may be older than this needs.")
		}
	}
	diags.Append(state.Set(ctx, m.refreshed(got))...)
}

func (r *projectSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m projectSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	got, err := r.client.GetShared(ctx, m.ID.ValueString())
	if tex.IsNotFound(err) {
		// Tex says so of every project while the org's projects are off.
		if all, listing := r.client.Projects(ctx); listing != nil || len(all) == 0 {
			resp.Diagnostics.AddError("The org's projects are off", "Tex answers for no project now, so it cannot say what "+m.Project.ValueString()+" gives its agents.")
			return
		}
	}
	if tex.IsNotFound(err) || errors.Is(err, tex.ErrArchived) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading the settings of project "+m.Project.ValueString(), glenMessage(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m.refreshed(got))...)
}

func (r *projectSettingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m projectSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	edit := projectSettingsModel{}.edit(m)
	if edit.Empty() {
		return
	}
	_, err := r.client.GetShared(ctx, m.ID.ValueString())
	if err == nil {
		_, err = r.client.PutShared(ctx, m.ID.ValueString(), edit)
	}
	if err != nil && !tex.IsNotFound(err) && !errors.Is(err, tex.ErrArchived) {
		resp.Diagnostics.AddError("Taking the settings off project "+m.Project.ValueString(), glenMessage(err))
	}
}

// ImportState takes a project by name or id, with every setting it has.
func (r *projectSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, ok := findProject(ctx, r.client, req.ID, &resp.Diagnostics)
	if !ok {
		return
	}
	got, err := r.client.GetShared(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Reading the settings of project "+req.ID, glenMessage(err))
		return
	}
	m := projectSettingsModel{Project: types.StringValue(req.ID), ID: types.StringValue(id), Notify: canonicalProjectNotify(got.Notify), Skill: canonicalSkills(got.Skills)}
	if got.Instructions != "" {
		m.Instructions = types.StringValue(got.Instructions)
	}
	if got := m.edit(projectSettingsModel{}); got.Empty() {
		resp.Diagnostics.AddError("Nothing to import", "Project "+req.ID+" gives its agents nothing yet. Apply the configuration to set it.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
