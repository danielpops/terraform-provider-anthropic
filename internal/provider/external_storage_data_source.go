// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

var (
	_ datasource.DataSource              = &ExternalStorageDataSource{}
	_ datasource.DataSourceWithConfigure = &ExternalStorageDataSource{}
	_ datasource.DataSource              = &ExternalStoragesDataSource{}
	_ datasource.DataSourceWithConfigure = &ExternalStoragesDataSource{}
)

func externalStorageDataSourceAttributes() map[string]schema.Attribute {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: desc, Computed: true}
	}
	boolean := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: desc, Computed: true}
	}
	return map[string]schema.Attribute{
		"id":                     str(externalStorageIDDesc),
		"display_name":           str("Human-friendly display name, or null if none was set."),
		"user_profile_id":        str(externalStorageProfileDesc),
		"status":                 str(externalStorageStatusDesc),
		"healthy":                boolean(externalStorageHealthyDesc),
		"last_checked_at":        str(externalStorageCheckedDesc),
		"removal_started":        boolean(externalStorageRemovalDesc),
		"setup_template_version": str(externalStorageTemplateDesc),
		"created_at":             str("RFC 3339 timestamp when the storage was created."),
		"updated_at":             str("RFC 3339 timestamp when the storage was last updated."),
		"provider_config": schema.SingleNestedAttribute{
			MarkdownDescription: externalStorageProviderDesc,
			Computed:            true,
			Attributes: map[string]schema.Attribute{
				"type":           str(externalStorageProviderTypes),
				"bucket_name":    str(externalStorageBucketDesc),
				"region":         str(externalStorageRegionDesc),
				"account_id":     str(externalStorageAccountDesc),
				"project_number": str(externalStorageProjectDesc),
			},
		},
	}
}

func NewExternalStorageDataSource() datasource.DataSource {
	return &ExternalStorageDataSource{}
}

type ExternalStorageDataSource struct {
	client *client.Client
}

func (d *ExternalStorageDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_external_storage"
}

func (d *ExternalStorageDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := externalStorageDataSourceAttributes()
	attrs["id"] = schema.StringAttribute{
		MarkdownDescription: externalStorageIDDesc,
		Required:            true,
		Validators:          []validator.String{idValidator()},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Looks up External Storage by ID (`/v1/organizations/external_storage/{id}`).",
		Attributes:          attrs,
	}
}

func (d *ExternalStorageDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClientOrDiag(req, resp)
}

func (d *ExternalStorageDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state ExternalStorageModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	storage, err := d.client.GetExternalStorage(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading External Storage", err.Error())
		return
	}
	mapExternalStorageToModel(storage, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func NewExternalStoragesDataSource() datasource.DataSource {
	return &ExternalStoragesDataSource{}
}

type ExternalStoragesDataSource struct {
	client *client.Client
}

type ExternalStoragesDataSourceModel struct {
	ExternalStorages []ExternalStorageModel `tfsdk:"external_storages"`
}

func (d *ExternalStoragesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_external_storages"
}

func (d *ExternalStoragesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Lists the organization's External Storage (`/v1/organizations/external_storage`), newest first.",
		Attributes: map[string]schema.Attribute{
			"external_storages": schema.ListNestedAttribute{
				MarkdownDescription: "External Storage in the organization.",
				Computed:            true,
				NestedObject:        schema.NestedAttributeObject{Attributes: externalStorageDataSourceAttributes()},
			},
		},
	}
}

func (d *ExternalStoragesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClientOrDiag(req, resp)
}

func (d *ExternalStoragesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	list, err := d.client.ListExternalStorage(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Listing External Storage", err.Error())
		return
	}
	state := ExternalStoragesDataSourceModel{ExternalStorages: make([]ExternalStorageModel, len(list))}
	for i := range list {
		mapExternalStorageToModel(&list[i], &state.ExternalStorages[i])
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
