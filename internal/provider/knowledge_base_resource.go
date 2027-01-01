package provider

import (
	"context"
	"fmt"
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

type knowledgeBaseModel struct {
	Name        types.String  `tfsdk:"name"`
	Description types.String  `tfsdk:"description"`
	Guidance    types.String  `tfsdk:"guidance"`
	Curator     *curatorModel `tfsdk:"curator"`
	Seed        types.Map     `tfsdk:"seed"`
	Version     types.Int64   `tfsdk:"version"`
}

type curatorModel struct {
	Model         types.String `tfsdk:"model"`
	TokensPerDay  types.Int64  `tfsdk:"tokens_per_day"`
	TokensPerTurn types.Int64  `tfsdk:"tokens_per_turn"`
}

func (m knowledgeBaseModel) spec() tex.KnowledgeBaseSpec {
	s := tex.KnowledgeBaseSpec{
		Name:        m.Name.ValueString(),
		Description: m.Description.ValueString(),
		Guidance:    m.Guidance.ValueStringPointer(),
	}
	if m.Curator != nil {
		s.Curator = tex.Curator{Model: m.Curator.Model.ValueString(), TokensPerDay: m.Curator.TokensPerDay.ValueInt64Pointer(), TokensPerTurn: m.Curator.TokensPerTurn.ValueInt64Pointer()}
	}
	return s
}

func knowledgeBaseModelOf(w tex.KnowledgeBase) knowledgeBaseModel {
	return knowledgeBaseModel{
		Name:        types.StringValue(w.Spec.Name),
		Description: types.StringValue(w.Spec.Description),
		Guidance:    types.StringPointerValue(w.Spec.Guidance),
		Curator: &curatorModel{
			Model:         types.StringValue(w.Spec.Curator.Model),
			TokensPerDay:  types.Int64PointerValue(w.Spec.Curator.TokensPerDay),
			TokensPerTurn: types.Int64PointerValue(w.Spec.Curator.TokensPerTurn),
		},
		Seed:    types.MapNull(types.StringType),
		Version: types.Int64Value(w.Version),
	}
}

// seedMessage is the message of the revision a seed makes.
const seedMessage = "Seeded from Terraform"

type knowledgeBaseResource struct {
	client *tex.Client
}

var (
	_ resource.ResourceWithConfigure      = &knowledgeBaseResource{}
	_ resource.ResourceWithImportState    = &knowledgeBaseResource{}
	_ resource.ResourceWithModifyPlan     = &knowledgeBaseResource{}
	_ resource.ResourceWithValidateConfig = &knowledgeBaseResource{}
)

func newKnowledgeBaseResource() resource.Resource { return &knowledgeBaseResource{} }

func (r *knowledgeBaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_knowledge_base"
}

func (r *knowledgeBaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Tex knowledge base: the files the agents that name it read, written by its curator. Every apply that changes it is a new version in Tex.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Description:   "The knowledge base's name, kebab-case. Changing it replaces the knowledge base.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				Description: "What the knowledge base is for. The console shows it and the curator reads it.",
				Required:    true,
			},
			"guidance": schema.StringAttribute{
				Description: "The team's direction to the curator, usually file(\"...\").",
				Optional:    true,
			},
			"seed": schema.MapAttribute{
				Description: "Starting pages, Markdown by path, usually `{ for f in fileset(\"${path.module}/knowledge\", \"**/*.md\") : f => file(\"${path.module}/knowledge/${f}\") }`. " +
					"Tex writes a page that is missing or empty and was never seeded, and updates one while it still has the text a seed last wrote. " +
					"Once the curator or a person changes, moves or deletes a page, it is theirs: an apply leaves it as it is and warns. " +
					"A page dropped from the seed stays in the knowledge base. The state holds the seed as configured, so the curator's edits never show as a change.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"version": schema.Int64Attribute{
				Description: "The knowledge base's version in Tex after the last apply or refresh.",
				Computed:    true,
			},
		},
		Blocks: map[string]schema.Block{
			"curator": schema.SingleNestedBlock{
				Description: "The curator Tex runs for this knowledge base. Required.",
				Attributes: map[string]schema.Attribute{
					"model":           schema.StringAttribute{Description: "The model the curator runs on.", Required: true},
					"tokens_per_day":  schema.Int64Attribute{Description: "What the curator may spend in a day, at least 1. Unset, no day has a limit. Cache reads count at a tenth of their tokens.", Optional: true},
					"tokens_per_turn": schema.Int64Attribute{Description: "What one turn of the curator may spend, at least 200,000, counted as tokens_per_day is. Unset, a turn has no token limit.", Optional: true},
				},
			},
		},
	}
}

func (r *knowledgeBaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *knowledgeBaseResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var curator types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("curator"), &curator)...)
	if curator.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("curator"), "Missing curator block",
			"A tex_knowledge_base needs a curator block that sets model.")
	}
}

func (r *knowledgeBaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var m knowledgeBaseModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ValidateKnowledgeBase(ctx, m.spec()); err != nil {
		resp.Diagnostics.AddError("Tex refused knowledge base "+m.Name.ValueString(), glenMessage(err))
	}
}

func (r *knowledgeBaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m knowledgeBaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	name := m.Name.ValueString()
	if _, err := r.client.GetKnowledgeBase(ctx, name); err == nil {
		resp.Diagnostics.AddError("KnowledgeBase already exists",
			fmt.Sprintf("Tex already has a knowledge base named %q. Import it with `terraform import <address> %s` to manage it here.", name, name))
		return
	} else if !tex.IsNotFound(err) {
		resp.Diagnostics.AddError("Reading knowledge base "+name, glenMessage(err))
		return
	}
	r.put(ctx, m, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || m.Seed.IsNull() {
		return
	}
	// A seed that fails leaves the new knowledge base made, with no seed in
	// the state, so the next plan sends it again. An error here would taint
	// the knowledge base, and the next apply would replace it.
	if err := r.seed(ctx, m, &resp.Diagnostics); err != "" {
		resp.Diagnostics.AddWarning("Tex did not seed knowledge base "+m.Name.ValueString(), err+" The next apply sends the seed again.")
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("seed"), types.MapNull(types.StringType))...)
	}
}

func (r *knowledgeBaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m knowledgeBaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	var was types.Map
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("seed"), &was)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || m.Seed.IsNull() || m.Seed.Equal(was) {
		return
	}
	if err := r.seed(ctx, m, &resp.Diagnostics); err != "" {
		resp.Diagnostics.AddError("Seeding knowledge base "+m.Name.ValueString(), err)
		// The state keeps the seed sent last, so the next plan sends this one again.
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("seed"), was)...)
	}
}

// seed sends the knowledge base's seed, and warns of the pages Tex left
// as someone made them. It answers why Tex refused it, or "".
func (r *knowledgeBaseResource) seed(ctx context.Context, m knowledgeBaseModel, diags *diag.Diagnostics) string {
	pages := map[string]string{}
	if d := m.Seed.ElementsAs(ctx, &pages, false); d.HasError() {
		return "The seed is not a map of strings."
	}
	name := m.Name.ValueString()
	got, err := r.client.SeedKnowledgeBase(ctx, name, tex.Seed{Pages: pages, Message: seedMessage})
	if err != nil {
		return glenMessage(err)
	}
	if len(got.Kept) > 0 {
		diags.AddWarning("Tex kept pages someone changed in knowledge base "+name,
			fmt.Sprintf("The curator or a person changed these pages since a seed wrote them, or wrote them first, so Tex left them as they are: %s.", strings.Join(got.Kept, ", ")))
	}
	if len(got.Gone) > 0 {
		diags.AddWarning("Tex left deleted pages gone in knowledge base "+name,
			fmt.Sprintf("Someone deleted or moved these seed pages, so Tex did not write them again: %s.", strings.Join(got.Gone, ", ")))
	}
	return ""
}

func (r *knowledgeBaseResource) put(ctx context.Context, m knowledgeBaseModel, state *tfsdk.State, diags *diag.Diagnostics) {
	w, err := r.client.PutKnowledgeBase(ctx, m.spec())
	if err != nil {
		diags.AddError("Writing knowledge base "+m.Name.ValueString(), glenMessage(err))
		return
	}
	m.Version = types.Int64Value(w.Version)
	diags.Append(state.Set(ctx, m)...)
}

func (r *knowledgeBaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var name types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	w, err := r.client.GetKnowledgeBase(ctx, name.ValueString())
	if tex.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading knowledge base "+name.ValueString(), glenMessage(err))
		return
	}
	m := knowledgeBaseModelOf(w)
	// Tex keeps no seed to read back: the state keeps the one configured.
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("seed"), &m.Seed)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *knowledgeBaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var name types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.client.DeleteKnowledgeBase(ctx, name.ValueString()); err != nil && !tex.IsNotFound(err) {
		resp.Diagnostics.AddError("Deleting knowledge base "+name.ValueString(), glenMessage(err))
	}
}

func (r *knowledgeBaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}
