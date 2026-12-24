package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

type webhookSecretModel struct {
	ID types.String `tfsdk:"id"`
	// The secret: write-only, so never in plan or state.
	SecretWO        types.String `tfsdk:"secret_wo"`
	SecretWOVersion types.Int64  `tfsdk:"secret_wo_version"`
	Path            types.String `tfsdk:"path"`
	SetBy           types.String `tfsdk:"set_by"`
}

// webhookSource is one of the org's webhooks: GitHub's, Stripe's, or the
// signed webhook any service can call.
type webhookSource struct {
	// name is Tex's: /v1/webhooks/<name>.
	name string
	// typeName follows the provider's name: tex_<typeName>.
	typeName string
	// said names the sender in messages: GitHub, Stripe.
	said        string
	description string
	secretDoc   string
	pathDoc     string
}

var (
	githubWebhook = webhookSource{
		name: "github", typeName: "github_webhook_secret", said: "GitHub",
		description: "The secret GitHub signs the org's webhook deliveries with, as the console's Settings sets it; agents with a webhook trigger on a github: event start on those deliveries. Tex keeps it in the org's vault and never answers it. One per org; destroying the resource removes it, and Tex then refuses every delivery.",
		secretDoc:   "The secret, the same as GitHub's webhook has.",
		pathDoc:     "The path on Tex's address that GitHub delivers to, for the webhook's Payload URL.",
	}
	stripeWebhook = webhookSource{
		name: "stripe", typeName: "stripe_webhook_secret", said: "Stripe",
		description: "The signing secret of a webhook in the org's own Stripe account, as the console's Settings, Stripe sets it; agents with a webhook trigger on a stripe: event, such as stripe:invoice.payment_failed, start on its deliveries. Tex keeps it in the org's vault and never answers it. One per org; destroying the resource removes it, and Tex then refuses every delivery.",
		secretDoc:   "The webhook's signing secret, which Stripe shows on the webhook's page in its Dashboard and which starts with whsec_.",
		pathDoc:     "The path on Tex's address for the Stripe webhook's endpoint URL.",
	}
	signedWebhook = webhookSource{
		name: "hook", typeName: "signed_webhook_secret", said: "signed webhook",
		description: "The secret any service signs its deliveries to the org's signed webhook with, as the console's Settings, Signed webhook sets it: a POST to the path followed by `/<event>`, with the header X-Tex-Signature-256 set to sha256= and the HMAC-SHA256 of the body in hex. Agents with a webhook trigger on `hook:<event>` start on those deliveries. Tex keeps it in the org's vault and never answers it. One per org; destroying the resource removes it, and Tex then refuses every delivery.",
		secretDoc:   "The secret, the same as the service signs with.",
		pathDoc:     "The path on Tex's address that the service delivers to, followed by `/<event>`.",
	}
)

type webhookSecretResource struct {
	client *tex.Client
	source webhookSource
}

var (
	_ resource.ResourceWithConfigure   = &webhookSecretResource{}
	_ resource.ResourceWithImportState = &webhookSecretResource{}
)

func newGitHubWebhookSecretResource() resource.Resource {
	return &webhookSecretResource{source: githubWebhook}
}

func newStripeWebhookSecretResource() resource.Resource {
	return &webhookSecretResource{source: stripeWebhook}
}

func newSignedWebhookSecretResource() resource.Resource {
	return &webhookSecretResource{source: signedWebhook}
}

func (r *webhookSecretResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.source.typeName
}

func (r *webhookSecretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: r.source.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Always " + r.source.name + ": the org has one.",
				Computed:    true,
			},
			"secret_wo": schema.StringAttribute{
				Description: r.source.secretDoc + " Write-only: Terraform sends it to Tex and keeps it in neither plan nor state. It is written at create and whenever secret_wo_version changes. Needs Terraform 1.11 or later. Left out, the resource keeps the secret someone set in the console or the API, and refuses to create while none is set: so a configuration need not hold the secret. Destroying the resource still removes it. Adding secret_wo later writes it only with a new secret_wo_version.",
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
			},
			"secret_wo_version": schema.Int64Attribute{
				Description: "Change it to write secret_wo again, such as to rotate the secret. Terraform compares it, never the secret.",
				Optional:    true,
			},
			"path": schema.StringAttribute{
				Description: r.source.pathDoc,
				Computed:    true,
			},
			"set_by": schema.StringAttribute{
				Description: "Who set the secret Tex holds, after the last apply or refresh.",
				Computed:    true,
			},
		},
	}
}

func (r *webhookSecretResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// shown reads what Tex shows of the secret into m; false when none is set.
func (r *webhookSecretResource) shown(ctx context.Context, m *webhookSecretModel, diags *diag.Diagnostics) bool {
	w, err := r.client.Webhook(ctx, r.source.name)
	if err != nil {
		diags.AddError("Reading the org's "+r.source.said+" webhook", glenMessage(err))
		return false
	}
	if !w.Secret.Set {
		return false
	}
	m.ID, m.Path, m.SetBy = types.StringValue(r.source.name), types.StringValue(w.Path), types.StringPointerValue(w.Secret.SetBy)
	return true
}

func (r *webhookSecretResource) write(ctx context.Context, m webhookSecretModel, config tfsdk.Config, state *tfsdk.State, diags *diag.Diagnostics) {
	var secret types.String
	diags.Append(config.GetAttribute(ctx, path.Root("secret_wo"), &secret)...)
	if diags.HasError() || !requireClient(r.client, diags) {
		return
	}
	if secret.IsNull() {
		// Kept: the secret Tex holds, set elsewhere.
		if !r.shown(ctx, &m, diags) && !diags.HasError() {
			diags.AddAttributeError(path.Root("secret_wo"), "No "+r.source.said+" webhook secret to keep",
				"Tex holds none for the org: set secret_wo, or set the secret in the console's Settings first.")
		}
		if diags.HasError() {
			return
		}
		diags.Append(state.Set(ctx, m)...)
		return
	}
	if err := r.client.PutWebhookSecret(ctx, r.source.name, secret.ValueString()); err != nil {
		diags.AddError("Tex refused the "+r.source.said+" webhook secret", glenMessage(err))
		return
	}
	if !r.shown(ctx, &m, diags) {
		diags.AddError("Reading the "+r.source.said+" webhook secret", "Tex took the secret and then showed none set.")
		return
	}
	m.SecretWO = types.StringNull()
	diags.Append(state.Set(ctx, m)...)
}

func (r *webhookSecretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m webhookSecretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, m, req.Config, &resp.State, &resp.Diagnostics)
}

func (r *webhookSecretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m webhookSecretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, m, req.Config, &resp.State, &resp.Diagnostics)
}

func (r *webhookSecretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m webhookSecretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	if !r.shown(ctx, &m, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.State.RemoveResource(ctx)
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *webhookSecretResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	if err := r.client.DeleteWebhookSecret(ctx, r.source.name); err != nil && !tex.IsNotFound(err) {
		resp.Diagnostics.AddError("Tex refused to remove the "+r.source.said+" webhook secret", glenMessage(err))
	}
}

// ImportState takes the source's name (github, stripe or hook): the org
// has one of each.
func (r *webhookSecretResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
