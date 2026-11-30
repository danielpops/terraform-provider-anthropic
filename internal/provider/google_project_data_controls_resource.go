// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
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

var googleBucketAttrTypes = map[string]attr.Type{
	"project_number": types.StringType,
	"bucket_name":    types.StringType,
}

type googleBucketModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	BucketName    types.String `tfsdk:"bucket_name"`
}

// GoogleDataControlsModel holds the attributes shared by the project and user profile data controls resources.
type GoogleDataControlsModel struct {
	CMEKExternalKeyIDs types.Map    `tfsdk:"cmek_external_key_ids"`
	StorageBuckets     types.Map    `tfsdk:"storage_buckets"`
	CMEKStatus         types.Map    `tfsdk:"cmek_status"`
	StorageStatus      types.Map    `tfsdk:"storage_status"`
	UpdatedAt          types.String `tfsdk:"updated_at"`
}

func googleDataControlsAttributes(owner string) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"cmek_external_key_ids": schema.MapAttribute{
			MarkdownDescription: "The External Key ID (`ekey_...`) to use for the " + owner + " in each region, keyed by region code such as `us`, `eu`, `sg` or `global`. " +
				"A non-empty map turns the customer-managed encryption key control on, and regions left out of the map have their key removed. " +
				"An empty map turns the control off and removes every region's key. Leave the attribute out to leave the control unmanaged. " +
				"A removed or replaced key is retired and must stay usable until the retirement ends, so do not delete the Cloud KMS key in the same change.",
			Optional:    true,
			ElementType: types.StringType,
			Validators:  []validator.Map{mapvalidator.ValueStringsAre(idValidator())},
		},
		"storage_buckets": schema.MapNestedAttribute{
			MarkdownDescription: "The Cloud Storage bucket to use for the " + owner + " in each region, keyed by region code. " +
				"A bucket can serve only one region. A non-empty map turns the customer-owned storage control on, and regions left out of the map have their bucket removed. " +
				"An empty map turns the control off and removes every region's bucket. Leave the attribute out to leave the control unmanaged. " +
				"A removed or replaced bucket is retired. Keep the bucket and Anthropic's access to it until the retirement ends.",
			Optional: true,
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					"project_number": schema.StringAttribute{
						MarkdownDescription: "The number of the Google Cloud project that holds the bucket, in decimal.",
						Required:            true,
						Validators:          []validator.String{googleProjectNumberValidator()},
					},
					"bucket_name": schema.StringAttribute{
						MarkdownDescription: "The bucket's Cloud Storage name.",
						Required:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
					},
				},
			},
		},
		"cmek_status": schema.MapAttribute{
			MarkdownDescription: "Each region's status for the encryption key control, keyed by region code: `not_configured`, `pending`, `active`, `failed` or `suspended`.",
			Computed:            true,
			ElementType:         types.StringType,
		},
		"storage_status": schema.MapAttribute{
			MarkdownDescription: "Each region's status for the storage control, keyed by region code: `not_configured`, `pending`, `active`, `failed` or `suspended`.",
			Computed:            true,
			ElementType:         types.StringType,
		},
		"updated_at": schema.StringAttribute{
			MarkdownDescription: "When an update last changed a control, or a region's status last changed, in RFC 3339 format.",
			Computed:            true,
		},
	}
}

func googleDataControlsConfigValidators() []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.AtLeastOneOf(path.MatchRoot("cmek_external_key_ids"), path.MatchRoot("storage_buckets")),
	}
}

// buildGoogleDataControlsUpdate turns the planned maps into an update request. Regions set on the API but
// missing from the plan are sent as null so the plan is authoritative. ok is false when neither control is managed.
func buildGoogleDataControlsUpdate(ctx context.Context, m *GoogleDataControlsModel, current *client.GoogleDataControls) (client.UpdateGoogleDataControlsRequest, bool, diag.Diagnostics) {
	var req client.UpdateGoogleDataControlsRequest
	var diags diag.Diagnostics

	if !m.CMEKExternalKeyIDs.IsNull() {
		var ids map[string]string
		diags.Append(m.CMEKExternalKeyIDs.ElementsAs(ctx, &ids, false)...)
		req.CMEK = &client.GoogleCMEKUpdate{Type: "disabled"}
		if len(ids) > 0 {
			out := map[string]*string{}
			for region, id := range ids {
				out[region] = &id
			}
			for region := range current.CMEK.ExternalKeyIDs {
				if _, ok := ids[region]; !ok {
					out[region] = nil
				}
			}
			req.CMEK = &client.GoogleCMEKUpdate{Type: "enabled", ExternalKeyIDs: out}
		}
	}

	if !m.StorageBuckets.IsNull() {
		var buckets map[string]googleBucketModel
		diags.Append(m.StorageBuckets.ElementsAs(ctx, &buckets, false)...)
		req.Storage = &client.GoogleStorageUpdate{Type: "disabled"}
		if len(buckets) > 0 {
			out := map[string]*client.GoogleBucketReference{}
			for region, b := range buckets {
				out[region] = &client.GoogleBucketReference{ProjectNumber: b.ProjectNumber.ValueString(), BucketName: b.BucketName.ValueString()}
			}
			for region := range current.Storage.Buckets {
				if _, ok := buckets[region]; !ok {
					out[region] = nil
				}
			}
			req.Storage = &client.GoogleStorageUpdate{Type: "enabled", Buckets: out}
		}
	}

	return req, req.CMEK != nil || req.Storage != nil, diags
}

// setGoogleDataControls copies the API object into the model. A control is written only when it is managed.
// When neither is set, which happens right after import, each control that is on is written.
func setGoogleDataControls(ctx context.Context, m *GoogleDataControlsModel, out *client.GoogleDataControls) diag.Diagnostics {
	var diags diag.Diagnostics
	importing := m.CMEKExternalKeyIDs.IsNull() && m.StorageBuckets.IsNull()
	var d diag.Diagnostics

	if (importing && out.CMEK.Type == "enabled") || !m.CMEKExternalKeyIDs.IsNull() {
		ids := map[string]string{}
		for region, id := range out.CMEK.ExternalKeyIDs {
			ids[region] = id
		}
		m.CMEKExternalKeyIDs, d = types.MapValueFrom(ctx, types.StringType, ids)
		diags.Append(d...)
	}
	if (importing && out.Storage.Type == "enabled") || !m.StorageBuckets.IsNull() {
		buckets := map[string]googleBucketModel{}
		for region, b := range out.Storage.Buckets {
			buckets[region] = googleBucketModel{ProjectNumber: types.StringValue(b.ProjectNumber), BucketName: types.StringValue(b.BucketName)}
		}
		m.StorageBuckets, d = types.MapValueFrom(ctx, types.ObjectType{AttrTypes: googleBucketAttrTypes}, buckets)
		diags.Append(d...)
	}

	m.CMEKStatus, d = types.MapValueFrom(ctx, types.StringType, googleRegionStatusTypes(out.CMEK.Status))
	diags.Append(d...)
	m.StorageStatus, d = types.MapValueFrom(ctx, types.StringType, googleRegionStatusTypes(out.Storage.Status))
	diags.Append(d...)
	m.UpdatedAt = types.StringValue(out.UpdatedAt)
	return diags
}

func googleRegionStatusTypes(in map[string]client.GoogleRegionStatus) map[string]string {
	out := map[string]string{}
	for region, s := range in {
		out[region] = s.Type
	}
	return out
}

// applyGoogleDataControls reads the current controls, sends the planned changes and stores the result.
// On create it warns about regions that are on the API but not in the configuration, since they are removed.
func applyGoogleDataControls(
	ctx context.Context,
	noun string,
	create bool,
	m *GoogleDataControlsModel,
	get func() (*client.GoogleDataControls, error),
	update func(client.UpdateGoogleDataControlsRequest) (*client.GoogleDataControls, error),
) (*client.GoogleDataControls, diag.Diagnostics) {
	var diags diag.Diagnostics
	out, err := get()
	if err != nil {
		diags.AddError("Error Reading "+noun, err.Error())
		return nil, diags
	}
	req, send, d := buildGoogleDataControlsUpdate(ctx, m, out)
	diags.Append(d...)
	if diags.HasError() {
		return nil, diags
	}
	if create {
		// A region is removed when it is sent as null or when the whole control is turned off.
		var keys, buckets []string
		if req.CMEK != nil {
			for region := range out.CMEK.ExternalKeyIDs {
				if req.CMEK.ExternalKeyIDs[region] == nil {
					keys = append(keys, region)
				}
			}
		}
		if req.Storage != nil {
			for region := range out.Storage.Buckets {
				if req.Storage.Buckets[region] == nil {
					buckets = append(buckets, region)
				}
			}
		}
		for control, regions := range map[string][]string{"encryption key": keys, "storage bucket": buckets} {
			if len(regions) > 0 {
				slices.Sort(regions)
				diags.AddWarning("Removing "+noun+" Regions",
					fmt.Sprintf("The %s control has regions that are not in the configuration, so create removes them: %s.", control, strings.Join(regions, ", ")))
			}
		}
	}
	if send {
		if out, err = update(req); err != nil {
			diags.AddError("Error Updating "+noun, err.Error())
			return nil, diags
		}
	}
	diags.Append(setGoogleDataControls(ctx, m, out)...)
	return out, diags
}

var (
	_ resource.Resource                     = &GoogleProjectDataControlsResource{}
	_ resource.ResourceWithConfigure        = &GoogleProjectDataControlsResource{}
	_ resource.ResourceWithImportState      = &GoogleProjectDataControlsResource{}
	_ resource.ResourceWithConfigValidators = &GoogleProjectDataControlsResource{}
)

func NewGoogleProjectDataControlsResource() resource.Resource {
	return &GoogleProjectDataControlsResource{}
}

type GoogleProjectDataControlsResource struct {
	client *client.Client
}

type GoogleProjectDataControlsModel struct {
	ID            types.String `tfsdk:"id"`
	ProjectNumber types.String `tfsdk:"project_number"`
	GoogleDataControlsModel
}

func (r *GoogleProjectDataControlsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_google_project_data_controls"
}

func (r *GoogleProjectDataControlsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := googleDataControlsAttributes("project's requests")
	attrs["id"] = schema.StringAttribute{
		MarkdownDescription: "The project number.",
		Computed:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	attrs["project_number"] = schema.StringAttribute{
		MarkdownDescription: "The number of the Google Cloud project, in decimal. The organization must have proved that it owns the project. Changing it forces a new resource.",
		Required:            true,
		Validators:          []validator.String{googleProjectNumberValidator()},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages the encryption key and storage bucket controls of a Google Cloud project for Claude on Google Cloud's Agent Platform " +
			"(`/v1/organizations/providers/google/projects/{project_number}/data_controls`). " +
			"The controls cover the project's requests that name no user profile, or a user profile that has no key or bucket of its own. " +
			"Create adopts the project's existing controls. " +
			"Updates need a credential that identifies a user or a service account with the `admin`, `owner` or `primary_owner` role. The API rejects an Admin API key with a `403` error. " +
			"Destroy only removes the resource from Terraform state and leaves the controls as they are. " +
			"Import with the project number.",
		Attributes: attrs,
	}
}

func (r *GoogleProjectDataControlsResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return googleDataControlsConfigValidators()
}

func (r *GoogleProjectDataControlsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *GoogleProjectDataControlsResource) apply(ctx context.Context, m *GoogleProjectDataControlsModel, create bool) diag.Diagnostics {
	project := m.ProjectNumber.ValueString()
	m.ID = types.StringValue(project)
	_, diags := applyGoogleDataControls(ctx, "Google Project Data Controls", create, &m.GoogleDataControlsModel,
		func() (*client.GoogleDataControls, error) { return r.client.GetGoogleProjectDataControls(ctx, project) },
		func(req client.UpdateGoogleDataControlsRequest) (*client.GoogleDataControls, error) {
			return r.client.UpdateGoogleProjectDataControls(ctx, project, req)
		},
	)
	return diags
}

func (r *GoogleProjectDataControlsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan GoogleProjectDataControlsModel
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

func (r *GoogleProjectDataControlsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state GoogleProjectDataControlsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.client.GetGoogleProjectDataControls(ctx, state.ProjectNumber.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Google Project Data Controls", err.Error())
		return
	}
	resp.Diagnostics.Append(setGoogleDataControls(ctx, &state.GoogleDataControlsModel, out)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *GoogleProjectDataControlsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan GoogleProjectDataControlsModel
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
func (r *GoogleProjectDataControlsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"Google Project Data Controls Left Unchanged",
		"anthropic_google_project_data_controls was removed from Terraform state. The project's data controls were not changed.",
	)
}

func (r *GoogleProjectDataControlsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !googleProjectNumberPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import Identifier", fmt.Sprintf("Expected a Google Cloud project number in decimal digits, got %q", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_number"), req.ID)...)
}
