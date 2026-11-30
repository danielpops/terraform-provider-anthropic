// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

const claudeCodeManagedSettingsDocDesc = "The whole Claude Code managed settings document as a JSON object, for example `jsonencode({ permissions = { deny = [\"WebFetch\"] } })`. " +
	"It replaces any stored document. The server stores at most 1 MiB. " +
	"A document that decodes to the same object as the stored one shows no diff. " +
	"The document is stored in Terraform state in plain text, so do not put secrets in it. Plans hide the value."

var (
	_ resource.Resource                = &ClaudeCodeManagedSettingsRBACGroupResource{}
	_ resource.ResourceWithConfigure   = &ClaudeCodeManagedSettingsRBACGroupResource{}
	_ resource.ResourceWithImportState = &ClaudeCodeManagedSettingsRBACGroupResource{}
)

func NewClaudeCodeManagedSettingsRBACGroupResource() resource.Resource {
	return &ClaudeCodeManagedSettingsRBACGroupResource{}
}

type ClaudeCodeManagedSettingsRBACGroupResource struct {
	client *client.Client
}

type ClaudeCodeManagedSettingsRBACGroupModel struct {
	ID              types.String `tfsdk:"id"`
	RBACGroupID     types.String `tfsdk:"rbac_group_id"`
	Settings        types.String `tfsdk:"settings"`
	RBACGroupStatus types.String `tfsdk:"rbac_group_status"`
	CreatedAt       types.String `tfsdk:"created_at"`
	UpdatedAt       types.String `tfsdk:"updated_at"`
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_claude_code_managed_settings_rbac_group"
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Beta. Manages one RBAC Group's Claude Code managed settings " +
			"(`/v1/organizations/claude_code/managed_settings/rbac_groups/{rbac_group_id}`). Claude Enterprise only.\n\n" +
			"Create replaces any settings the group already has. New settings join the end of the RBAC Group order, and existing settings keep their place. " +
			"Members receive these settings only while `anthropic_claude_code_managed_settings_configuration` sets `mode = \"rbac_groups\"`. " +
			"Once any group has settings, a switch to `rbac_groups` mode no longer copies the organization settings into the default settings.\n\n" +
			"Destroy deletes the group's settings and removes the group from the RBAC Group order.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `rbac_group_id`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"rbac_group_id": schema.StringAttribute{
				MarkdownDescription: "RBAC Group ID (`rbac_group_...`), for example `anthropic_rbac_group.example.id`.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{idValidator()},
			},
			"settings": schema.StringAttribute{
				MarkdownDescription: claudeCodeManagedSettingsDocDesc,
				Required:            true,
				Sensitive:           true,
				Validators:          []validator.String{settingsDocumentValidator{}},
			},
			"rbac_group_status": schema.StringAttribute{
				MarkdownDescription: "Whether the group is still one of the organization's RBAC Groups: `active`, `deleted`, or `unknown` if that cannot be checked right now. " +
					"A deleted group's settings stay in the order but match no member.",
				Computed: true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the settings document this group uses was first stored. It changes if the group gets a different document.",
				Computed:            true,
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the group's settings or its position in the order last changed.",
				Computed:            true,
			},
		},
	}
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ClaudeCodeManagedSettingsRBACGroupResource) set(ctx context.Context, m *ClaudeCodeManagedSettingsRBACGroupModel) error {
	doc, err := expandSettingsDocument(m.Settings)
	if err != nil {
		return err
	}
	s, err := r.client.SetClaudeCodeRBACGroupManagedSettings(ctx, m.RBACGroupID.ValueString(), doc)
	if err != nil {
		return err
	}
	mapClaudeCodeRBACGroupManagedSettings(s, m)
	return nil
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClaudeCodeManagedSettingsRBACGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Setting Claude Code RBAC Group Managed Settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClaudeCodeManagedSettingsRBACGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetClaudeCodeRBACGroupManagedSettings(ctx, state.RBACGroupID.ValueString())
	if err != nil {
		if rbacGroupSettingsGone(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Claude Code RBAC Group Managed Settings", err.Error())
		return
	}
	mapClaudeCodeRBACGroupManagedSettings(s, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ClaudeCodeManagedSettingsRBACGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Updating Claude Code RBAC Group Managed Settings", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ClaudeCodeManagedSettingsRBACGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The settings are already gone, including on a retried delete that first returned 503.
	if err := r.client.DeleteClaudeCodeRBACGroupManagedSettings(ctx, state.RBACGroupID.ValueString()); err != nil && !rbacGroupSettingsGone(err) {
		resp.Diagnostics.AddError("Error Deleting Claude Code RBAC Group Managed Settings", err.Error())
	}
}

// rbacGroupSettingsGone reports a 404 that means the group has no settings. Any other 404 is an error.
func rbacGroupSettingsGone(err error) bool {
	return client.IsNotFound(err) && client.ErrorCode(err) == client.ErrorCodeRBACGroupManagedSettingsNotFound
}

func (r *ClaudeCodeManagedSettingsRBACGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourceIDPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import Identifier",
			fmt.Sprintf("Expected an RBAC Group ID matching %s, got %q", resourceIDPattern.String(), req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("rbac_group_id"), req.ID)...)
}

func mapClaudeCodeRBACGroupManagedSettings(s *client.ClaudeCodeRBACGroupManagedSettings, m *ClaudeCodeManagedSettingsRBACGroupModel) {
	m.ID = types.StringValue(s.RBACGroupID)
	m.RBACGroupID = types.StringValue(s.RBACGroupID)
	m.Settings = flattenSettingsDocument(m.Settings, s.Settings)
	m.RBACGroupStatus = types.StringValue(s.RBACGroupStatus.Type)
	m.CreatedAt = types.StringValue(s.CreatedAt)
	m.UpdatedAt = types.StringValue(s.UpdatedAt)
}

// decodeSettingsObject decodes a JSON object with numbers kept as json.Number, so large integers compare exactly.
func decodeSettingsObject(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after the JSON object")
	}
	if doc == nil {
		return nil, fmt.Errorf("got null")
	}
	return doc, nil
}

// expandSettingsDocument checks the attribute is a JSON object and returns it compacted, with numbers as written.
// It never returns nil, because nil clears default settings.
func expandSettingsDocument(v types.String) (json.RawMessage, error) {
	if _, err := decodeSettingsObject([]byte(v.ValueString())); err != nil {
		return nil, fmt.Errorf("settings must be a JSON object: %w", err)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(v.ValueString())); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// flattenSettingsDocument keeps the prior JSON string when it decodes to the same object,
// so formatting or key order differences do not show as a diff. A null (damaged) document is null.
func flattenSettingsDocument(prior types.String, doc json.RawMessage) types.String {
	got, err := decodeSettingsObject(doc)
	if err != nil {
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		if p, err := decodeSettingsObject([]byte(prior.ValueString())); err == nil && reflect.DeepEqual(p, got) {
			return prior
		}
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, doc); err != nil {
		return types.StringNull()
	}
	return types.StringValue(buf.String())
}

type settingsDocumentValidator struct{}

func (v settingsDocumentValidator) Description(_ context.Context) string {
	return "must be a JSON object"
}

func (v settingsDocumentValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v settingsDocumentValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := decodeSettingsObject([]byte(req.ConfigValue.ValueString())); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Managed Settings Document", "settings must be a JSON object: "+err.Error())
	}
}
