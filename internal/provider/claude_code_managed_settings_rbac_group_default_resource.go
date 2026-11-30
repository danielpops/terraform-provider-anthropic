// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

// claudeCodeRBACGroupDefaultID is the fixed ID of the per-organization default managed settings singleton.
const claudeCodeRBACGroupDefaultID = "claude_code_managed_settings_rbac_group_default"

var (
	_ resource.Resource                = &ClaudeCodeManagedSettingsRBACGroupDefaultResource{}
	_ resource.ResourceWithConfigure   = &ClaudeCodeManagedSettingsRBACGroupDefaultResource{}
	_ resource.ResourceWithImportState = &ClaudeCodeManagedSettingsRBACGroupDefaultResource{}
)

func NewClaudeCodeManagedSettingsRBACGroupDefaultResource() resource.Resource {
	return &ClaudeCodeManagedSettingsRBACGroupDefaultResource{}
}

type ClaudeCodeManagedSettingsRBACGroupDefaultResource struct {
	client *client.Client
}

type ClaudeCodeManagedSettingsRBACGroupDefaultModel struct {
	ID        types.String `tfsdk:"id"`
	Settings  types.String `tfsdk:"settings"`
	UpdatedAt types.String `tfsdk:"updated_at"`
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_claude_code_managed_settings_rbac_group_default"
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages the default Claude Code managed settings " +
			"(`/v1/organizations/claude_code/managed_settings/rbac_group_default`). Claude Enterprise only. " +
			"In `rbac_groups` mode, members who belong to no RBAC Group in the RBAC Group order receive these settings. " +
			"Declare it at most once per organization. Create replaces any default settings already stored.\n\n" +
			"Destroy clears the default settings. In `rbac_groups` mode, members in no listed RBAC Group then receive no settings. " +
			"Import with the fixed ID `" + claudeCodeRBACGroupDefaultID + "`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `" + claudeCodeRBACGroupDefaultID + "`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"settings": schema.StringAttribute{
				MarkdownDescription: claudeCodeManagedSettingsDocDesc,
				Required:            true,
				Sensitive:           true,
				Validators:          []validator.String{settingsDocumentValidator{}},
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the default settings last changed.",
				Computed:            true,
			},
		},
	}
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) set(ctx context.Context, m *ClaudeCodeManagedSettingsRBACGroupDefaultModel) error {
	doc, err := expandSettingsDocument(m.Settings)
	if err != nil {
		return err
	}
	s, err := r.client.SetClaudeCodeRBACGroupDefaultManagedSettings(ctx, doc)
	if err != nil {
		return err
	}
	mapClaudeCodeRBACGroupDefault(s, m)
	return nil
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClaudeCodeManagedSettingsRBACGroupDefaultModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Setting Claude Code Default Managed Settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClaudeCodeManagedSettingsRBACGroupDefaultModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A 404 here means the beta is not enabled, so it is an error rather than a removal.
	s, err := r.client.GetClaudeCodeRBACGroupDefaultManagedSettings(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Claude Code Default Managed Settings", err.Error())
		return
	}
	if s.UpdatedAt == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	mapClaudeCodeRBACGroupDefault(s, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ClaudeCodeManagedSettingsRBACGroupDefaultModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Updating Claude Code Default Managed Settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if _, err := r.client.SetClaudeCodeRBACGroupDefaultManagedSettings(ctx, nil); err != nil {
		resp.Diagnostics.AddError("Error Clearing Claude Code Default Managed Settings", err.Error())
	}
}

func (r *ClaudeCodeManagedSettingsRBACGroupDefaultResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != claudeCodeRBACGroupDefaultID {
		resp.Diagnostics.AddError("Invalid Import Identifier", fmt.Sprintf("Expected %q, got %q", claudeCodeRBACGroupDefaultID, req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func mapClaudeCodeRBACGroupDefault(s *client.ClaudeCodeRBACGroupDefaultManagedSettings, m *ClaudeCodeManagedSettingsRBACGroupDefaultModel) {
	m.ID = types.StringValue(claudeCodeRBACGroupDefaultID)
	m.Settings = flattenSettingsDocument(m.Settings, s.Settings)
	m.UpdatedAt = types.StringPointerValue(s.UpdatedAt)
}
