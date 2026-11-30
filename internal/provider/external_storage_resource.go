// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

const externalStoragePending = "pending_configuration"

var (
	_ resource.Resource                   = &ExternalStorageResource{}
	_ resource.ResourceWithConfigure      = &ExternalStorageResource{}
	_ resource.ResourceWithImportState    = &ExternalStorageResource{}
	_ resource.ResourceWithValidateConfig = &ExternalStorageResource{}
)

func NewExternalStorageResource() resource.Resource {
	return &ExternalStorageResource{}
}

type ExternalStorageResource struct {
	client *client.Client
}

type ExternalStorageProviderConfigModel struct {
	Type          types.String `tfsdk:"type"`
	BucketName    types.String `tfsdk:"bucket_name"`
	Region        types.String `tfsdk:"region"`
	AccountID     types.String `tfsdk:"account_id"`
	ProjectNumber types.String `tfsdk:"project_number"`
}

type ExternalStorageModel struct {
	ID                   types.String                        `tfsdk:"id"`
	DisplayName          types.String                        `tfsdk:"display_name"`
	UserProfileID        types.String                        `tfsdk:"user_profile_id"`
	ProviderConfig       *ExternalStorageProviderConfigModel `tfsdk:"provider_config"`
	Status               types.String                        `tfsdk:"status"`
	Healthy              types.Bool                          `tfsdk:"healthy"`
	LastCheckedAt        types.String                        `tfsdk:"last_checked_at"`
	RemovalStarted       types.Bool                          `tfsdk:"removal_started"`
	SetupTemplateVersion types.String                        `tfsdk:"setup_template_version"`
	CreatedAt            types.String                        `tfsdk:"created_at"`
	UpdatedAt            types.String                        `tfsdk:"updated_at"`
}

type ExternalStorageResourceModel struct {
	ExternalStorageModel
	Activate types.Bool `tfsdk:"activate"`
}

const (
	externalStorageStatusDesc    = "Lifecycle status: `pending_configuration`, `available`, `active` (attached to at least one workspace) or `draining`."
	externalStorageHealthyDesc   = "Whether the bucket passed its latest recorded check. Null while pending. It can stay `true` after the bucket stops working, so do not use it for monitoring."
	externalStorageCheckedDesc   = "RFC 3339 timestamp of the bucket's latest recorded check. Null while pending."
	externalStorageRemovalDesc   = "Draining only. True once a delete has started removing the storage, which cannot be undone. Another delete finishes the removal."
	externalStorageTemplateDesc  = "Version of Anthropic's setup template whose IAM role names the storage was found to use at activation. Null if none was recorded."
	externalStorageProfileDesc   = "User profile the storage is bound to, or null if unbound."
	externalStorageIDDesc        = "Identifier of the external storage (`estrg_...`)."
	externalStorageBucketDesc    = "Bucket name, without `s3://` or `gs://`."
	externalStorageRegionDesc    = "The bucket's region. For Google Cloud, a single region such as `us-east5`. Dual-regions and multi-regions are not supported."
	externalStorageAccountDesc   = "AWS only. 12-digit ID of the AWS account that owns the bucket."
	externalStorageProjectDesc   = "Google Cloud only. Project number, not project ID, of the project that holds the bucket."
	externalStorageProviderDesc  = "Bucket location in the organization's own cloud account."
	externalStorageProviderTypes = "Cloud provider: `aws` or `gcp`."
)

func (r *ExternalStorageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_external_storage"
}

func (r *ExternalStorageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computedString := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: desc, Computed: true}
	}
	computedBool := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: desc, Computed: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages an External Storage bucket (`/v1/organizations/external_storage`). " +
			"External Storage registers an Amazon S3 or Google Cloud Storage bucket in the organization's own cloud account. " +
			"Anthropic writes inference data to it from each workspace it is attached to. " +
			"New storage starts as `pending_configuration` and is verified when activated. " +
			"Only `display_name` can be changed in place. " +
			"Delete fails while a workspace uses the storage. On draining storage, a delete can start a removal that cannot be undone, and another delete finishes it. Changing `provider_config` or `user_profile_id` deletes the storage first, so the same applies. " +
			"Import with the external storage ID (`estrg_...`). ARN-form IDs, used on Claude Platform on AWS, are not supported yet.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: externalStorageIDDesc,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"display_name": schema.StringAttribute{
				MarkdownDescription: "Human-friendly display name. Removing it from config clears the name.",
				Optional:            true,
				Validators:          []validator.String{nonEmptyStringValidator()},
			},
			"user_profile_id": schema.StringAttribute{
				MarkdownDescription: "User profile to bind the storage to. Bound storage can only be attached to workspaces with this profile, and the bucket's setup must name the same ID. Changing it forces new storage.",
				Optional:            true,
				Validators:          []validator.String{idValidator()},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"provider_config": schema.SingleNestedAttribute{
				MarkdownDescription: externalStorageProviderDesc + " Changing it forces new storage.",
				Required:            true,
				PlanModifiers:       []planmodifier.Object{objectplanmodifier.RequiresReplace()},
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						MarkdownDescription: externalStorageProviderTypes,
						Required:            true,
						Validators:          []validator.String{stringvalidator.OneOf("aws", "gcp")},
					},
					"bucket_name": schema.StringAttribute{
						MarkdownDescription: externalStorageBucketDesc,
						Required:            true,
						Validators:          []validator.String{nonEmptyStringValidator()},
					},
					"region": schema.StringAttribute{
						MarkdownDescription: externalStorageRegionDesc,
						Required:            true,
						Validators:          []validator.String{nonEmptyStringValidator()},
					},
					"account_id": schema.StringAttribute{
						MarkdownDescription: externalStorageAccountDesc + " Required when `type` is `aws`.",
						Optional:            true,
						Validators:          []validator.String{nonEmptyStringValidator()},
					},
					"project_number": schema.StringAttribute{
						MarkdownDescription: externalStorageProjectDesc + " Required when `type` is `gcp`.",
						Optional:            true,
						Validators:          []validator.String{nonEmptyStringValidator()},
					},
				},
			},
			"activate": schema.BoolAttribute{
				MarkdownDescription: "Whether to verify the bucket and make the storage available. Set it once the bucket's IAM setup is in place. " +
					"Activation is one way. Setting it back to `false` does not deactivate the storage. " +
					"If storage is still pending, including after a failed activation on create, the provider reads this as `false`, so the next apply retries activation.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"status":                 computedString(externalStorageStatusDesc),
			"healthy":                computedBool(externalStorageHealthyDesc),
			"last_checked_at":        computedString(externalStorageCheckedDesc),
			"removal_started":        computedBool(externalStorageRemovalDesc),
			"setup_template_version": computedString(externalStorageTemplateDesc),
			"created_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the storage was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": computedString("RFC 3339 timestamp when the storage was last updated."),
		},
	}
}

func (r *ExternalStorageResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ, acct, proj types.String
	base := path.Root("provider_config")
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, base.AtName("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, base.AtName("account_id"), &acct)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, base.AtName("project_number"), &proj)...)
	if resp.Diagnostics.HasError() || typ.IsNull() || typ.IsUnknown() {
		return
	}
	isAWS := typ.ValueString() == "aws"
	check := func(attr string, v types.String, want bool, typ string) {
		p := base.AtName(attr)
		if want && v.IsNull() {
			resp.Diagnostics.AddAttributeError(p, "Missing Attribute", fmt.Sprintf("%s is required when type is %q.", attr, typ))
		}
		if !want && !v.IsNull() && !v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(p, "Unexpected Attribute", fmt.Sprintf("%s applies only when type is %q.", attr, typ))
		}
	}
	check("account_id", acct, isAWS, "aws")
	check("project_number", proj, !isAWS, "gcp")
}

func (r *ExternalStorageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func mapExternalStorageToModel(s *client.ExternalStorage, m *ExternalStorageModel) {
	m.ID = types.StringValue(s.ID)
	m.DisplayName = types.StringPointerValue(s.DisplayName)
	m.UserProfileID = types.StringPointerValue(s.UserProfileID)
	m.Status = types.StringValue(s.Status.Type)
	m.Healthy = types.BoolPointerValue(s.Status.Healthy)
	m.LastCheckedAt = types.StringPointerValue(s.Status.LastCheckedAt)
	m.RemovalStarted = types.BoolPointerValue(s.Status.RemovalStarted)
	m.SetupTemplateVersion = types.StringPointerValue(s.SetupTemplateVersion)
	m.CreatedAt = types.StringValue(s.CreatedAt)
	m.UpdatedAt = types.StringValue(s.UpdatedAt)
	pc := s.ProviderConfig
	m.ProviderConfig = &ExternalStorageProviderConfigModel{
		Type:          types.StringValue(pc.Type),
		BucketName:    types.StringValue(pc.BucketName),
		Region:        types.StringValue(pc.Region),
		AccountID:     emptyStringAsNull(pc.AccountID),
		ProjectNumber: emptyStringAsNull(pc.ProjectNumber),
	}
}

func (m *ExternalStorageResourceModel) setFromAPI(s *client.ExternalStorage) {
	mapExternalStorageToModel(s, &m.ExternalStorageModel)
	switch {
	case s.Status.Type == externalStoragePending:
		m.Activate = types.BoolValue(false)
	case m.Activate.IsNull() || m.Activate.IsUnknown():
		m.Activate = types.BoolValue(true)
	}
}

func (r *ExternalStorageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ExternalStorageResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	pc := plan.ProviderConfig
	storage, err := r.client.CreateExternalStorage(ctx, client.CreateExternalStorageRequest{
		ProviderConfig: client.ExternalStorageProviderConfig{
			Type:          pc.Type.ValueString(),
			BucketName:    pc.BucketName.ValueString(),
			Region:        pc.Region.ValueString(),
			AccountID:     pc.AccountID.ValueString(),
			ProjectNumber: pc.ProjectNumber.ValueString(),
		},
		DisplayName:   optionalString(plan.DisplayName),
		UserProfileID: optionalString(plan.UserProfileID),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error Creating External Storage", err.Error())
		return
	}

	wantActive := plan.Activate.ValueBool()
	plan.setFromAPI(storage)
	// Save the ID before activating so a failed verification does not orphan the storage.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !wantActive {
		return
	}

	plan.Activate = types.BoolValue(true)
	activated, err := r.client.ActivateExternalStorage(ctx, storage.ID)
	if err != nil {
		// Terraform requires activate to match the plan here. Read turns it to false while the storage is pending.
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("activate"), true)...)
		resp.Diagnostics.AddWarning("External Storage Not Activated",
			"The storage was created but activation failed. The next plan shows activate changing to true, and that apply retries activation. "+err.Error())
		return
	}
	plan.setFromAPI(activated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ExternalStorageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ExternalStorageResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	storage, err := r.client.GetExternalStorage(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading External Storage", err.Error())
		return
	}

	state.setFromAPI(storage)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ExternalStorageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ExternalStorageResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	var storage *client.ExternalStorage
	var err error
	if !plan.DisplayName.Equal(state.DisplayName) {
		storage, err = r.client.UpdateExternalStorage(ctx, id, client.UpdateExternalStorageRequest{DisplayName: optionalString(plan.DisplayName)})
		if err != nil {
			resp.Diagnostics.AddError("Error Updating External Storage", err.Error())
			return
		}
	}
	// Activating storage that is not pending returns it unchanged, so this does not depend on a fresh status.
	if plan.Activate.ValueBool() {
		storage, err = r.client.ActivateExternalStorage(ctx, id)
		if err != nil {
			resp.Diagnostics.AddError("Error Activating External Storage", err.Error())
			return
		}
	}
	if storage == nil {
		storage, err = r.client.GetExternalStorage(ctx, id)
		if err != nil {
			resp.Diagnostics.AddError("Error Reading External Storage", err.Error())
			return
		}
	}

	plan.setFromAPI(storage)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ExternalStorageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ExternalStorageResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteExternalStorage(ctx, state.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Error Deleting External Storage", err.Error())
	}
}

func (r *ExternalStorageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourceIDPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError(
			"Invalid Import Identifier",
			fmt.Sprintf("Expected external storage ID matching %s, got %q", resourceIDPattern.String(), req.ID),
		)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
