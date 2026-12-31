package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

type keptDataModel struct {
	Allowed   types.Bool   `tfsdk:"allowed"`
	AllowedBy types.String `tfsdk:"allowed_by"`
	AllowedAt types.String `tfsdk:"allowed_at"`
}

type keptDataResource struct {
	client *tex.Client
}

var (
	_ resource.ResourceWithConfigure   = &keptDataResource{}
	_ resource.ResourceWithImportState = &keptDataResource{}
)

func newKeptDataResource() resource.Resource { return &keptDataResource{} }

func (r *keptDataResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_openrouter_kept_data"
}

func (r *keptDataResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Whether the org's agents may use OpenRouter models whose hosts may keep prompts and answers, as the console's Settings sets it. Claude, which goes only to Anthropic, needs no yes. An org has one such setting, so declare at most one. The provider's token must be an admin's. Destroying it sets the org back to Tex's default, which allows none.",
		Attributes: map[string]schema.Attribute{
			"allowed": schema.BoolAttribute{
				Description: "Whether agents may use those models.",
				Required:    true,
			},
			"allowed_by": schema.StringAttribute{
				Description: "Who allowed it, after the last apply or refresh; null while it is not allowed.",
				Computed:    true,
			},
			"allowed_at": schema.StringAttribute{
				Description: "When it was allowed, after the last apply or refresh; null while it is not allowed.",
				Computed:    true,
			},
		},
	}
}

func (r *keptDataResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// read sets state to the setting as Tex answers it.
func (r *keptDataResource) read(ctx context.Context, state *tfsdk.State, diags *diag.Diagnostics) {
	keys, err := r.client.ModelKeys(ctx)
	if err != nil {
		diags.AddError("Reading whether OpenRouter hosts may keep data", glenMessage(err))
		return
	}
	k := keys["openrouter"].KeptData
	diags.Append(state.Set(ctx, keptDataModel{
		Allowed:   types.BoolValue(k.Allowed),
		AllowedBy: types.StringPointerValue(k.By),
		AllowedAt: types.StringPointerValue(k.At),
	})...)
}

func (r *keptDataResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var m keptDataModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() || !requireClient(r.client, diags) {
		return
	}
	if err := r.client.PutKeptData(ctx, m.Allowed.ValueBool()); err != nil {
		diags.AddError("Tex refused the setting", glenMessage(err))
		return
	}
	r.read(ctx, state, diags)
}

func (r *keptDataResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *keptDataResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *keptDataResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	if requireClient(r.client, &resp.Diagnostics) {
		r.read(ctx, &resp.State, &resp.Diagnostics)
	}
}

// Delete takes the yes back: hosts may keep data only while the
// configuration says so.
func (r *keptDataResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.client.PutKeptData(ctx, false); err != nil {
		resp.Diagnostics.AddError("Tex refused the setting", glenMessage(err))
	}
}

// ImportState takes any id, since an org has one such setting.
func (r *keptDataResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if requireClient(r.client, &resp.Diagnostics) {
		r.read(ctx, &resp.State, &resp.Diagnostics)
	}
}
