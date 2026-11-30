// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

var (
	_ resource.Resource                = &ClaudeTagBundleResource{}
	_ resource.ResourceWithConfigure   = &ClaudeTagBundleResource{}
	_ resource.ResourceWithImportState = &ClaudeTagBundleResource{}
)

func NewClaudeTagBundleResource() resource.Resource {
	return &ClaudeTagBundleResource{}
}

type ClaudeTagBundleResource struct {
	client *client.Client
}

func (r *ClaudeTagBundleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_claude_tag_bundle"
}

func (r *ClaudeTagBundleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Experimental. Manages the instructions of an existing Claude Tag (Claude in Slack) Bundle " +
			"(`/v1/organizations/claude_tag/bundles/{bundle_id}`). Bundles are created in claude.ai, so create adopts the Bundle by its ID. " +
			"Create fails when the Bundle already has instructions that differ from `instructions`. Import the Bundle to manage existing instructions. Removing `instructions` from the configuration later clears them. Some Bundles are managed in claude.ai, and the API refuses to update them.\n\n" +
			"Destroy only removes the Bundle from Terraform state. The Bundle keeps its instructions. " +
			"To clear them, remove `instructions` from the configuration and apply before destroying.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the Bundle to manage (`capp_...`).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{idValidator()},
			},
			"instructions": schema.StringAttribute{
				MarkdownDescription: claudeTagBundleInstructionsDesc + " Up to 10,000 bytes. Changes apply to sessions that start after the update.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 10000),
					stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must not be only whitespace"),
				},
			},
			"display_name": schema.StringAttribute{
				MarkdownDescription: "Bundle name. Set in claude.ai.",
				Computed:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "What the Bundle is for. Set in claude.ai. Null when it has none.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the Bundle was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of the last change to the Bundle.",
				Computed:            true,
			},
		},
	}
}

func (r *ClaudeTagBundleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ClaudeTagBundleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClaudeTagBundleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := r.client.GetClaudeTagBundle(ctx, plan.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Claude Tag Bundle", err.Error())
		return
	}
	// Create only adopts a Bundle with no instructions or the same ones, so it never replaces text set elsewhere.
	if b.Instructions != nil && (plan.Instructions.IsNull() || strings.TrimSpace(plan.Instructions.ValueString()) != *b.Instructions) {
		resp.Diagnostics.AddError("Claude Tag Bundle Has Instructions",
			fmt.Sprintf("Bundle %s already has instructions. Import it to manage them, or clear them in claude.ai, then apply again.", plan.ID.ValueString()))
		return
	}
	if plan.Instructions.IsNull() || b.Instructions != nil {
		mapClaudeTagBundleResource(b, &plan)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	if err := r.update(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Updating Claude Tag Bundle", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ClaudeTagBundleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClaudeTagBundleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := r.client.GetClaudeTagBundle(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error Reading Claude Tag Bundle", err.Error())
		return
	}
	mapClaudeTagBundleResource(b, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClaudeTagBundleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ClaudeTagBundleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.update(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Error Updating Claude Tag Bundle", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the Bundle. There is no API to delete a Bundle, and its instructions are left as they are.
func (r *ClaudeTagBundleResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"Claude Tag Bundle Left In Place",
		"anthropic_claude_tag_bundle was removed from Terraform state. The Bundle and its instructions were not changed. "+
			"To clear the instructions, use claude.ai or the API.",
	)
}

func (r *ClaudeTagBundleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourceIDPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import Identifier",
			fmt.Sprintf("Expected a Claude Tag Bundle ID matching %s, got %q", resourceIDPattern.String(), req.ID))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// update sets the Bundle's instructions. Null in the plan sends null, which clears them.
func (r *ClaudeTagBundleResource) update(ctx context.Context, m *ClaudeTagBundleModel) error {
	b, err := r.client.UpdateClaudeTagBundle(ctx, m.ID.ValueString(), client.UpdateClaudeTagBundleRequest{
		Instructions: m.Instructions.ValueStringPointer(),
	})
	if err != nil {
		return err
	}
	mapClaudeTagBundleResource(b, m)
	return nil
}

// mapClaudeTagBundleResource maps the API Bundle. A prior value that differs only by surrounding whitespace (a heredoc's trailing newline) is kept.
func mapClaudeTagBundleResource(b *client.ClaudeTagBundle, m *ClaudeTagBundleModel) {
	prior := m.Instructions
	*m = mapClaudeTagBundle(*b)
	if b.Instructions != nil && !prior.IsNull() && !prior.IsUnknown() && strings.TrimSpace(prior.ValueString()) == *b.Instructions {
		m.Instructions = prior
	}
}
