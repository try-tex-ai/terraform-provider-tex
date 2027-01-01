package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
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

// repositoryName is owner/name, as GitHub has it.
var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

type projectRepositoriesModel struct {
	Project types.String `tfsdk:"project"`
	ID      types.String `tfsdk:"project_id"`
	// Each is nil when the configuration leaves it out.
	Read  []string `tfsdk:"read"`
	Write []string `tfsdk:"write"`
}

func (m projectRepositoriesModel) all() []tex.Repository {
	var all []tex.Repository
	for _, name := range m.Read {
		all = append(all, tex.Repository{Name: name, Level: tex.Reads})
	}
	for _, name := range m.Write {
		all = append(all, tex.Repository{Name: name, Level: tex.Writes})
	}
	return all
}

// with is m with the repositories Tex has. A name stays as it was written
// while it differs from Tex's in case alone, which GitHub does not tell apart.
func (m projectRepositoriesModel) with(got tex.ProjectRepositories) projectRepositoriesModel {
	names := func(level string, was []string) []string {
		var now []string
		for _, r := range got.Repositories {
			if r.Level != level {
				continue
			}
			name := r.Name
			for _, w := range was {
				if strings.EqualFold(w, name) {
					name = w
				}
			}
			now = append(now, name)
		}
		if now == nil && was != nil {
			return []string{}
		}
		return now
	}
	m.Read, m.Write = names(tex.Reads, m.Read), names(tex.Writes, m.Write)
	return m
}

type projectRepositoriesResource struct {
	client *tex.Client
}

var (
	_ resource.ResourceWithConfigure      = &projectRepositoriesResource{}
	_ resource.ResourceWithImportState    = &projectRepositoriesResource{}
	_ resource.ResourceWithModifyPlan     = &projectRepositoriesResource{}
	_ resource.ResourceWithValidateConfig = &projectRepositoriesResource{}
)

func newProjectRepositoriesResource() resource.Resource { return &projectRepositoriesResource{} }

func (r *projectRepositoriesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_repositories"
}

func (r *projectRepositoriesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The GitHub repositories the agents of one project use through Tex's GitHub App: these and no others. They are of those the org has, which an owner of the GitHub account ticks in the console, in Settings under GitHub, as Terraform cannot. GitHub shares commits among a repository and its forks, so agents that read one may be able to read the others. The project itself is made in Tex. Destroying this leaves the project with no repositories.",
		Attributes: map[string]schema.Attribute{
			"project": schema.StringAttribute{
				Description: "The project, by its name in Tex or its id; general is the one every org starts with. Naming another project takes the repositories from the old one and gives them to the new one. An id outlives a new name.",
				Required:    true,
			},
			"project_id": schema.StringAttribute{
				Description:   "The project's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"read": schema.SetAttribute{
				Description: "The repositories its agents read and do not write to, each as owner/name.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"write": schema.SetAttribute{
				Description: "The repositories its agents read, push branches to, and open and merge pull requests in, each as owner/name. Tex refuses one that the org only reads.",
				ElementType: types.StringType,
				Optional:    true,
			},
		},
	}
}

func (r *projectRepositoriesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *projectRepositoriesResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	seen := map[string]bool{}
	for _, at := range []string{"read", "write"} {
		var set types.Set
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(at), &set)...)
		for _, v := range set.Elements() {
			name, ok := v.(types.String)
			if !ok || name.IsUnknown() {
				continue
			}
			key := strings.ToLower(name.ValueString())
			switch {
			case !repositoryName.MatchString(name.ValueString()):
				resp.Diagnostics.AddAttributeError(path.Root(at), "Not a repository", fmt.Sprintf("%q is not a GitHub repository: write it as owner/name.", name.ValueString()))
			case seen[key]:
				resp.Diagnostics.AddAttributeError(path.Root(at), "Repository named twice", fmt.Sprintf("%s is named twice. One in write is read too.", name.ValueString()))
			}
			seen[key] = true
		}
	}
}

// ModifyPlan replaces the resource when project names another project, and not
// when it names the same one in another way: by its id, or by a new name.
func (r *projectRepositoriesResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var was, now, id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("project"), &was)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("project_id"), &id)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("project"), &now)...)
	if resp.Diagnostics.HasError() || now.Equal(was) {
		return
	}
	if !now.IsUnknown() {
		if !requireClient(r.client, &resp.Diagnostics) {
			return
		}
		found, ok := r.find(ctx, now.ValueString(), &resp.Diagnostics)
		if !ok || found == id.ValueString() {
			return
		}
	}
	resp.RequiresReplace = append(resp.RequiresReplace, path.Root("project"))
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("project_id"), types.StringUnknown())...)
}

// repositories is what the project uses, or false when the org has no such
// project any more, as when it was archived.
func (r *projectRepositoriesResource) repositories(ctx context.Context, id string) (tex.ProjectRepositories, bool, error) {
	got, err := r.client.GetProjectRepositories(ctx, id)
	if err == nil || tex.IsNotFound(err) {
		return got, err == nil, nil
	}
	var refused *tex.Error
	if errors.As(err, &refused) && refused.Status == http.StatusConflict {
		all, listing := r.client.Projects(ctx)
		if listing == nil && !slices.ContainsFunc(all, func(p tex.Project) bool { return p.ID == id }) {
			return got, false, nil
		}
	}
	return got, true, err
}

// find is the id of the project that named is the id or the name of.
func (r *projectRepositoriesResource) find(ctx context.Context, named string, diags *diag.Diagnostics) (string, bool) {
	all, err := r.client.Projects(ctx)
	if err != nil {
		diags.AddError("Reading the org's projects", glenMessage(err))
		return "", false
	}
	for _, p := range all {
		if p.ID == named {
			return p.ID, true
		}
	}
	for _, p := range all {
		if strings.EqualFold(p.Name, named) {
			return p.ID, true
		}
	}
	diags.AddError("No such project", fmt.Sprintf("The org has no project %q that is not archived. Make it in Tex first.", named))
	return "", false
}

func (r *projectRepositoriesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m projectRepositoriesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	named := m.Project.ValueString()
	id, ok := r.find(ctx, named, &resp.Diagnostics)
	if !ok {
		return
	}
	got, err := r.client.GetProjectRepositories(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Reading the repositories of project "+named, glenMessage(err))
		return
	}
	if len(got.Repositories) > 0 {
		resp.Diagnostics.AddError("The project has repositories already",
			fmt.Sprintf("Project %s uses %d. Import them with `terraform import <address> %s` to manage them here.", named, len(got.Repositories), "'"+named+"'"))
		return
	}
	m.ID = types.StringValue(id)
	r.put(ctx, m, &resp.State, &resp.Diagnostics)
}

func (r *projectRepositoriesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m projectRepositoriesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	r.put(ctx, m, &resp.State, &resp.Diagnostics)
}

func (r *projectRepositoriesResource) put(ctx context.Context, m projectRepositoriesModel, state *tfsdk.State, diags *diag.Diagnostics) {
	got, err := r.client.PutProjectRepositories(ctx, m.ID.ValueString(), m.all())
	if err != nil {
		diags.AddError("Setting the repositories of project "+m.Project.ValueString(), glenMessage(err))
		return
	}
	if len(got.Warnings) > 0 {
		diags.AddWarning("Project "+m.Project.ValueString()+" has its repositories, and something is left to do", strings.Join(got.Warnings, " "))
	}
	diags.Append(state.Set(ctx, m.with(got))...)
}

func (r *projectRepositoriesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m projectRepositoriesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	got, found, err := r.repositories(ctx, m.ID.ValueString())
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading the repositories of project "+m.Project.ValueString(), glenMessage(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m.with(got))...)
}

func (r *projectRepositoriesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m projectRepositoriesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	// With GitHub disconnected a project has none, and Tex takes no list.
	got, _, err := r.repositories(ctx, m.ID.ValueString())
	if err == nil && len(got.Repositories) > 0 {
		_, err = r.client.PutProjectRepositories(ctx, m.ID.ValueString(), nil)
	}
	if err != nil && !tex.IsNotFound(err) {
		resp.Diagnostics.AddError("Taking the repositories from project "+m.Project.ValueString(), glenMessage(err))
	}
}

// ImportState takes a project by name or id, with the repositories it uses.
func (r *projectRepositoriesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, ok := r.find(ctx, req.ID, &resp.Diagnostics)
	if !ok {
		return
	}
	got, err := r.client.GetProjectRepositories(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Reading the repositories of project "+req.ID, glenMessage(err))
		return
	}
	m := projectRepositoriesModel{Project: types.StringValue(req.ID), ID: types.StringValue(id)}
	resp.Diagnostics.Append(resp.State.Set(ctx, m.with(got))...)
}
