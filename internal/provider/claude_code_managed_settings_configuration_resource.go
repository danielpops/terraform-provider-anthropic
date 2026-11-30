// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

// claudeCodeManagedSettingsConfigurationID is the fixed ID of the per-organization configuration singleton.
const claudeCodeManagedSettingsConfigurationID = "claude_code_managed_settings_configuration"

var (
	_ resource.Resource                = &ClaudeCodeManagedSettingsConfigurationResource{}
	_ resource.ResourceWithConfigure   = &ClaudeCodeManagedSettingsConfigurationResource{}
	_ resource.ResourceWithImportState = &ClaudeCodeManagedSettingsConfigurationResource{}
)

func NewClaudeCodeManagedSettingsConfigurationResource() resource.Resource {
	return &ClaudeCodeManagedSettingsConfigurationResource{}
}

type ClaudeCodeManagedSettingsConfigurationResource struct {
	client *client.Client
}

type ClaudeCodeManagedSettingsConfigurationModel struct {
	ID                      types.String `tfsdk:"id"`
	Mode                    types.String `tfsdk:"mode"`
	RBACGroupOrder          types.List   `tfsdk:"rbac_group_order"`
	EffectiveRBACGroupOrder types.List   `tfsdk:"effective_rbac_group_order"`
	ModeUpdatedAt           types.String `tfsdk:"mode_updated_at"`
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_claude_code_managed_settings_configuration"
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages how the organization serves Claude Code managed settings " +
			"(`/v1/organizations/claude_code/managed_settings/configuration`): the mode and the RBAC Group order. Claude Enterprise only. " +
			"The organization settings document itself is set in claude.ai, not through this resource. Declare it at most once per organization.\n\n" +
			"A switch to `rbac_groups` mode with no RBAC Group settings and no default settings copies the organization settings into new default settings. " +
			"Once any group has settings, the switch does not copy them, so members in no listed RBAC Group receive no settings unless " +
			"`anthropic_claude_code_managed_settings_rbac_group_default` is set first. Use `depends_on` to order them.\n\n" +
			"Destroy only removes it from Terraform state and leaves the mode and order as they are. " +
			"Destroying it together with the RBAC Group settings and the default settings leaves the organization in `rbac_groups` mode with no settings, so members receive no managed settings. " +
			"To serve the organization settings again, set `mode` to `organization` and apply before destroying. " +
			"Import with the fixed ID `" + claudeCodeManagedSettingsConfigurationID + "`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `" + claudeCodeManagedSettingsConfigurationID + "`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"mode": schema.StringAttribute{
				MarkdownDescription: "How the organization serves managed settings. In `organization` mode every member receives the organization settings set in claude.ai. " +
					"In `rbac_groups` mode each member receives the settings of the first RBAC Group in the order that they belong to, " +
					"and a member in none of them receives the default settings, or no settings if no default is set.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("organization", "rbac_groups")},
			},
			"rbac_group_order": schema.ListAttribute{
				MarkdownDescription: "RBAC Group IDs that take precedence, highest first. Each must already have settings, for example " +
					"`anthropic_claude_code_managed_settings_rbac_group.example.rbac_group_id`. " +
					"Groups with settings that are not listed keep their relative order after the listed ones. " +
					"Leave unset to leave the order as it is.",
				ElementType: types.StringType,
				Optional:    true,
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(idValidator()),
				},
			},
			"effective_rbac_group_order": schema.ListAttribute{
				MarkdownDescription: "The ID of every RBAC Group with settings, deleted groups included, highest precedence first, as the API reports it.",
				ElementType:         types.StringType,
				Computed:            true,
			},
			"mode_updated_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the mode last changed, or null if it never has.",
				Computed:            true,
			},
		},
	}
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

const orderConflictRetries = 3

// apply sends the configured IDs first, then the other groups in their current order. The order is read fresh,
// so a group being destroyed in the same apply is still listed. A 409 retries the read and write.
func (r *ClaudeCodeManagedSettingsConfigurationResource) apply(ctx context.Context, m *ClaudeCodeManagedSettingsConfigurationModel) diag.Diagnostics {
	var diags diag.Diagnostics
	var configured []string
	if !m.RBACGroupOrder.IsNull() {
		diags.Append(m.RBACGroupOrder.ElementsAs(ctx, &configured, false)...)
		if diags.HasError() {
			return diags
		}
	}
	var out *client.ClaudeCodeManagedSettingsConfiguration
	var err error
	for range orderConflictRetries {
		req := client.UpdateClaudeCodeManagedSettingsConfigurationRequest{
			Mode: &client.ClaudeCodeManagedSettingsTypeRef{Type: m.Mode.ValueString()},
		}
		if configured != nil {
			cur, getErr := r.client.GetClaudeCodeManagedSettingsConfiguration(ctx)
			if getErr != nil {
				diags.AddError("Error Reading Claude Code Managed Settings Configuration", getErr.Error())
				return diags
			}
			full := slices.Clone(configured)
			for _, id := range cur.RBACGroupOrder {
				if !slices.Contains(configured, id) {
					full = append(full, id)
				}
			}
			req.RBACGroupOrder = full
			req.RBACGroupOrderVersion = cur.RBACGroupOrderVersion
		}
		out, err = r.client.UpdateClaudeCodeManagedSettingsConfiguration(ctx, req)
		if configured == nil || !client.IsConflict(err) {
			break
		}
	}
	if err != nil {
		diags.AddError("Error Updating Claude Code Managed Settings Configuration", err.Error())
		return diags
	}
	diags.Append(mapClaudeCodeManagedSettingsConfiguration(ctx, out, m)...)
	return diags
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClaudeCodeManagedSettingsConfigurationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClaudeCodeManagedSettingsConfigurationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A 404 here means the beta is not enabled, so it is an error rather than a removal.
	cur, err := r.client.GetClaudeCodeManagedSettingsConfiguration(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Claude Code Managed Settings Configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(mapClaudeCodeManagedSettingsConfiguration(ctx, cur, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !state.RBACGroupOrder.IsNull() {
		var configured []string
		resp.Diagnostics.Append(state.RBACGroupOrder.ElementsAs(ctx, &configured, false)...)
		prefix := cur.RBACGroupOrder[:min(len(configured), len(cur.RBACGroupOrder))]
		if !slices.Equal(prefix, configured) {
			v, d := types.ListValueFrom(ctx, types.StringType, prefix)
			resp.Diagnostics.Append(d...)
			state.RBACGroupOrder = v
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ClaudeCodeManagedSettingsConfigurationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the singleton. Switching the mode back could change every member's settings.
func (r *ClaudeCodeManagedSettingsConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"Claude Code Managed Settings Configuration Left Unchanged",
		"anthropic_claude_code_managed_settings_configuration was removed from Terraform state. The organization's mode and RBAC Group order were not changed.",
	)
}

func (r *ClaudeCodeManagedSettingsConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != claudeCodeManagedSettingsConfigurationID {
		resp.Diagnostics.AddError("Invalid Import Identifier", fmt.Sprintf("Expected %q, got %q", claudeCodeManagedSettingsConfigurationID, req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func mapClaudeCodeManagedSettingsConfiguration(ctx context.Context, c *client.ClaudeCodeManagedSettingsConfiguration, m *ClaudeCodeManagedSettingsConfigurationModel) diag.Diagnostics {
	m.ID = types.StringValue(claudeCodeManagedSettingsConfigurationID)
	m.Mode = types.StringValue(c.Mode.Type)
	m.ModeUpdatedAt = types.StringPointerValue(c.ModeUpdatedAt)
	order := c.RBACGroupOrder
	if order == nil {
		order = []string{}
	}
	v, diags := types.ListValueFrom(ctx, types.StringType, order)
	m.EffectiveRBACGroupOrder = v
	return diags
}
