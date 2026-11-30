// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

var (
	_ resource.Resource                     = &UserProfileGoogleDataControlsResource{}
	_ resource.ResourceWithConfigure        = &UserProfileGoogleDataControlsResource{}
	_ resource.ResourceWithImportState      = &UserProfileGoogleDataControlsResource{}
	_ resource.ResourceWithConfigValidators = &UserProfileGoogleDataControlsResource{}
)

func NewUserProfileGoogleDataControlsResource() resource.Resource {
	return &UserProfileGoogleDataControlsResource{}
}

type UserProfileGoogleDataControlsResource struct {
	client *client.Client
}

type UserProfileGoogleDataControlsModel struct {
	ID               types.String `tfsdk:"id"`
	UserProfileID    types.String `tfsdk:"user_profile_id"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	BucketLabelValue types.String `tfsdk:"bucket_label_value"`
	GoogleDataControlsModel
}

func (r *UserProfileGoogleDataControlsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_profile_google_data_controls"
}

func (r *UserProfileGoogleDataControlsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := googleDataControlsAttributes("user profile")
	attrs["id"] = schema.StringAttribute{
		MarkdownDescription: "The user profile ID, followed by `/` and the workspace ID when `workspace_id` is set.",
		Computed:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	attrs["user_profile_id"] = schema.StringAttribute{
		MarkdownDescription: "The ID of the user profile (`uprof_...`). Changing it forces a new resource.",
		Required:            true,
		Validators:          []validator.String{idValidator()},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["workspace_id"] = schema.StringAttribute{
		MarkdownDescription: "The workspace to send in the `anthropic-workspace-id` header. It is only needed when the provider's credential can act on more than one workspace. Changing it forces a new resource.",
		Optional:            true,
		Validators:          []validator.String{idValidator()},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["bucket_label_value"] = schema.StringAttribute{
		MarkdownDescription: "The label value that every bucket set up for this user profile must have. It never changes.",
		Computed:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages the encryption key and storage bucket controls of a user profile for Claude on Google Cloud's Agent Platform " +
			"(`/v1/user_profiles/{user_profile_id}/providers/google/data_controls`). " +
			"The keys and buckets belong to the end customer that the user profile represents. " +
			"Create adopts the user profile's existing controls. " +
			"Destroy only removes the resource from Terraform state and leaves the controls as they are. " +
			"Import with the user profile ID, or with `user_profile_id/workspace_id` when `workspace_id` is set.",
		Attributes: attrs,
	}
}

func (r *UserProfileGoogleDataControlsResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return googleDataControlsConfigValidators()
}

func (r *UserProfileGoogleDataControlsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func userProfileGoogleDataControlsID(profileID, workspaceID string) string {
	if workspaceID == "" {
		return profileID
	}
	return profileID + "/" + workspaceID
}

func (r *UserProfileGoogleDataControlsResource) apply(ctx context.Context, m *UserProfileGoogleDataControlsModel, create bool) diag.Diagnostics {
	profile, ws := m.UserProfileID.ValueString(), m.WorkspaceID.ValueString()
	m.ID = types.StringValue(userProfileGoogleDataControlsID(profile, ws))
	out, diags := applyGoogleDataControls(ctx, "User Profile Google Data Controls", create, &m.GoogleDataControlsModel,
		func() (*client.GoogleDataControls, error) {
			return r.client.GetUserProfileGoogleDataControls(ctx, profile, ws)
		},
		func(req client.UpdateGoogleDataControlsRequest) (*client.GoogleDataControls, error) {
			return r.client.UpdateUserProfileGoogleDataControls(ctx, profile, ws, req)
		},
	)
	if out != nil {
		m.BucketLabelValue = types.StringValue(out.BucketLabelValue)
	}
	return diags
}

func (r *UserProfileGoogleDataControlsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan UserProfileGoogleDataControlsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &plan, true)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *UserProfileGoogleDataControlsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state UserProfileGoogleDataControlsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.client.GetUserProfileGoogleDataControls(ctx, state.UserProfileID.ValueString(), state.WorkspaceID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading User Profile Google Data Controls", err.Error())
		return
	}
	state.BucketLabelValue = types.StringValue(out.BucketLabelValue)
	resp.Diagnostics.Append(setGoogleDataControls(ctx, &state.GoogleDataControlsModel, out)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *UserProfileGoogleDataControlsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan UserProfileGoogleDataControlsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &plan, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the controls. The API has no delete, and turning a control off could cut off access to stored data.
func (r *UserProfileGoogleDataControlsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"User Profile Google Data Controls Left Unchanged",
		"anthropic_user_profile_google_data_controls was removed from Terraform state. The user profile's data controls were not changed.",
	)
}

func (r *UserProfileGoogleDataControlsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profileID, ws := req.ID, ""
	if strings.Contains(req.ID, "/") {
		var err error
		if profileID, ws, err = splitCompositeID(req.ID, "user_profile_id", "workspace_id"); err != nil {
			resp.Diagnostics.AddError("Invalid Import Identifier", err.Error())
			return
		}
	} else if !resourceIDPattern.MatchString(profileID) {
		resp.Diagnostics.AddError("Invalid Import Identifier", fmt.Sprintf("invalid user_profile_id %q: must contain only alphanumeric characters, underscores, or hyphens", profileID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_profile_id"), profileID)...)
	if ws != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace_id"), ws)...)
	}
}
