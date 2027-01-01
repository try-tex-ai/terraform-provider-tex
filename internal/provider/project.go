package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// anotherProject plans a resource of one project again when its project names
// another one, and not when it names the same one in another way: by its id,
// or by a new name.
func anotherProject(ctx context.Context, client *tex.Client, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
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
		if !requireClient(client, &resp.Diagnostics) {
			return
		}
		found, ok := findProject(ctx, client, now.ValueString(), &resp.Diagnostics)
		if !ok || found == id.ValueString() {
			return
		}
	}
	resp.RequiresReplace = append(resp.RequiresReplace, path.Root("project"))
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("project_id"), types.StringUnknown())...)
}

// findProject is the id of the project that named is the id or the name of.
func findProject(ctx context.Context, client *tex.Client, named string, diags *diag.Diagnostics) (string, bool) {
	all, err := client.Projects(ctx)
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
