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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

var (
	_ resource.Resource                = &ClaudeTagSlackWorkspaceResource{}
	_ resource.ResourceWithConfigure   = &ClaudeTagSlackWorkspaceResource{}
	_ resource.ResourceWithImportState = &ClaudeTagSlackWorkspaceResource{}
)

func NewClaudeTagSlackWorkspaceResource() resource.Resource {
	return &ClaudeTagSlackWorkspaceResource{}
}

type ClaudeTagSlackWorkspaceResource struct {
	client *client.Client
}

type ClaudeTagSlackWorkspaceResourceModel struct {
	ID               types.String `tfsdk:"id"`
	SlackWorkspaceID types.String `tfsdk:"slack_workspace_id"`
	ClaudeTagSettingsModel
	DisableOnDestroy types.Bool   `tfsdk:"disable_on_destroy"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

func (r *ClaudeTagSlackWorkspaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_claude_tag_slack_workspace"
}

func (r *ClaudeTagSlackWorkspaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Experimental. Manages the settings of a Slack workspace connected to Claude Tag (Claude in Slack) " +
			"(`/v1/organizations/claude_tag/slack_workspaces`). Workspaces are connected in claude.ai, so create adopts an " +
			"existing one. Settings left unset are cleared so they are inherited, and a cleared setting cannot be restored.\n\n" +
			"`enabled` is required: clearing a stored `false` would turn Claude on in every channel of the workspace that " +
			"does not store its own value. A workspace connected in claude.ai stores `enabled = false` until Claude Tag is " +
			"launched there. Import the workspace and run a plan first to see what it stores.\n\n" +
			"The API cannot disconnect a workspace, so destroy turns Claude off in it (`enabled = false`) and leaves " +
			"its other settings as they are. Channels that store their own `enabled = true` keep Claude on. " +
			"Set `disable_on_destroy = false` to only remove the workspace from Terraform state.\n\n" +
			"~> **Removing this resource from the configuration turns Claude off in the workspace.** To stop managing " +
			"a workspace without changing it, first apply `disable_on_destroy = false`, or use a `removed` block with " +
			"`destroy = false`. When renaming the resource, use a `moved` block.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Claude Tag workspace identifier (`slws_...`).",
				Computed:            true,
				PlanModifiers:       keep,
			},
			"slack_workspace_id": schema.StringAttribute{
				MarkdownDescription: claudeTagSlackWorkspaceDsc,
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.RegexMatches(slackWorkspaceIDPattern, "must be a Slack workspace ID starting with T")},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether Claude is on in the workspace. Channels that store their own `enabled` override it.",
				Required:            true,
			},
			"environment_id": schema.StringAttribute{
				MarkdownDescription: claudeTagEnvironmentDesc,
				Optional:            true,
				Validators:          []validator.String{idValidator()},
			},
			"guest_policy": schema.StringAttribute{
				MarkdownDescription: "What Claude does in a channel while a Slack guest is in it: `allow`, `restrict`, or `channel_only`. " +
					"Null means not stored here (inherited). Clearing `restrict` can let Claude answer in channels with guests in them.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.OneOf(claudeTagGuestPolicies...)},
			},
			"instructions": schema.StringAttribute{
				MarkdownDescription: claudeTagInstructionsDesc,
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 8192)},
			},
			"model": schema.StringAttribute{
				MarkdownDescription: claudeTagModelDesc,
				Optional:            true,
				Validators:          []validator.String{nonEmptyStringValidator()},
			},
			"disable_on_destroy": schema.BoolAttribute{
				MarkdownDescription: "Whether destroy turns Claude off in the workspace (`enabled = false`) before removing it from " +
					"Terraform state. When `false`, destroy only removes it from state and changes nothing. Defaults to `true`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the workspace was set up.",
				Computed:            true,
				PlanModifiers:       keep,
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of the last change to Claude Tag's record of the workspace.",
				Computed:            true,
			},
		},
	}
}

func (r *ClaudeTagSlackWorkspaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData),
		)
		return
	}
	r.client = c
}

func (r *ClaudeTagSlackWorkspaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClaudeTagSlackWorkspaceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slackID := plan.SlackWorkspaceID.ValueString()
	found, err := r.client.ListClaudeTagSlackWorkspaces(ctx, slackID, false)
	if err != nil {
		resp.Diagnostics.AddError("Error Looking Up Claude Tag Slack Workspace", err.Error())
		return
	}
	if len(found) != 1 {
		resp.Diagnostics.AddError("Claude Tag Slack Workspace Not Connected",
			fmt.Sprintf("Expected one Claude Tag workspace for Slack workspace %s, found %d. Connect the workspace in claude.ai first.", slackID, len(found)))
		return
	}

	ws, err := r.client.UpdateClaudeTagSlackWorkspace(ctx, found[0].ID, client.UpdateClaudeTagSettingsRequest{
		Settings: claudeTagSettingsRequest(plan.ClaudeTagSettingsModel, types.StringNull()),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error Applying Claude Tag Slack Workspace Settings", err.Error())
		return
	}
	mapClaudeTagSlackWorkspaceResource(ws, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeTagSlackWorkspaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClaudeTagSlackWorkspaceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ws, err := r.client.GetClaudeTagSlackWorkspace(ctx, state.ID.ValueString(), false)
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Claude Tag Slack Workspace", err.Error())
		return
	}
	mapClaudeTagSlackWorkspaceResource(ws, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClaudeTagSlackWorkspaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ClaudeTagSlackWorkspaceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ws, err := r.client.UpdateClaudeTagSlackWorkspace(ctx, plan.ID.ValueString(), client.UpdateClaudeTagSettingsRequest{
		Settings: claudeTagSettingsRequest(plan.ClaudeTagSettingsModel, types.StringNull()),
	})
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Claude Tag Slack Workspace", err.Error())
		return
	}
	mapClaudeTagSlackWorkspaceResource(ws, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete turns Claude off unless disable_on_destroy is false. The API cannot disconnect a workspace;
// that is done in claude.ai.
func (r *ClaudeTagSlackWorkspaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ClaudeTagSlackWorkspaceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if state.DisableOnDestroy.IsNull() || state.DisableOnDestroy.ValueBool() {
		if _, err := r.client.DisableClaudeTagSlackWorkspace(ctx, state.ID.ValueString()); err != nil && !client.IsNotFound(err) {
			resp.Diagnostics.AddError("Error Turning Claude Off In Claude Tag Slack Workspace", err.Error())
			return
		}
		resp.Diagnostics.AddWarning(
			"Claude Tag Slack Workspace Disabled",
			"Claude was turned off in the workspace (enabled = false) and anthropic_claude_tag_slack_workspace was removed from "+
				"Terraform state. Its other settings were not changed. To disconnect the workspace, use claude.ai.",
		)
		return
	}
	resp.Diagnostics.AddWarning(
		"Claude Tag Slack Workspace Left In Place",
		"anthropic_claude_tag_slack_workspace was removed from Terraform state. The workspace and its settings were not changed. "+
			"To disconnect the workspace, use claude.ai.",
	)
}

func (r *ClaudeTagSlackWorkspaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !claudeTagSlackWorkspaceIDPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import Identifier",
			fmt.Sprintf("Expected a Claude Tag Slack workspace ID matching %s, got %q", claudeTagSlackWorkspaceIDPattern.String(), req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	// Not stored by the API: import the default so a configuration that leaves it out plans no change.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("disable_on_destroy"), true)...)
}

func mapClaudeTagSlackWorkspaceResource(ws *client.ClaudeTagSlackWorkspace, m *ClaudeTagSlackWorkspaceResourceModel) {
	m.ID = types.StringValue(ws.ID)
	m.SlackWorkspaceID = types.StringValue(ws.Slack.WorkspaceID)
	mapClaudeTagSettings(ws.Settings, &m.ClaudeTagSettingsModel)
	m.CreatedAt = types.StringValue(ws.CreatedAt)
	m.UpdatedAt = types.StringValue(ws.UpdatedAt)
}
