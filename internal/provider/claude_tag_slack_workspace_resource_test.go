// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestClaudeTagSlackWorkspaceResource(t *testing.T) {
	mock := newMockAnthropicServer(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			st := claudeTagState(mock)
			ws := st.workspaces["slws_test01"]
			if st.workspaceDeletes != 0 || ws == nil {
				return fmt.Errorf("destroy must leave the workspace in place (deletes sent: %d)", st.workspaceDeletes)
			}
			// disable_on_destroy defaults to true: only enabled changes.
			if ws.Settings.Enabled == nil || *ws.Settings.Enabled {
				return fmt.Errorf("destroy must turn Claude off in the workspace")
			}
			if ws.Settings.Instructions == nil || *ws.Settings.Instructions != "Answer in full sentences." {
				return fmt.Errorf("destroy must leave the workspace's other settings, got instructions=%v", ws.Settings.Instructions)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Adopts the workspace connected in claude.ai and applies its settings.
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_slack_workspace" "main" {
  slack_workspace_id = "T00000000"
  enabled            = true
  model              = "claude-example-model"
  guest_policy       = "restrict"
  instructions       = <<-EOT
    Answer briefly.
  EOT
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "id", "slws_test01"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "enabled", "true"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "model", "claude-example-model"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "guest_policy", "restrict"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "instructions", "Answer briefly.\n"),
					resource.TestCheckResourceAttrSet("anthropic_claude_tag_slack_workspace.main", "created_at"),
				),
			},
			// Settings removed from the configuration are cleared on the server.
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_slack_workspace" "main" {
  slack_workspace_id = "T00000000"
  enabled            = true
  instructions       = "Answer in full sentences."
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "enabled", "true"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "disable_on_destroy", "true"),
					resource.TestCheckNoResourceAttr("anthropic_claude_tag_slack_workspace.main", "model"),
					resource.TestCheckNoResourceAttr("anthropic_claude_tag_slack_workspace.main", "guest_policy"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "instructions", "Answer in full sentences."),
					func(_ *terraform.State) error {
						mock.mu.Lock()
						defer mock.mu.Unlock()
						s := claudeTagState(mock).workspaces["slws_test01"].Settings
						if s.Model != nil || s.GuestPolicy != nil {
							return fmt.Errorf("expected model and guest_policy cleared, got model=%v guest_policy=%v", s.Model, s.GuestPolicy)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      "anthropic_claude_tag_slack_workspace.main",
				ImportState:       true,
				ImportStateId:     "slws_test01",
				ImportStateVerify: true,
			},
		},
	})
}

func TestClaudeTagSlackWorkspaceResourceForgetOnDestroy(t *testing.T) {
	mock := newMockAnthropicServer(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			st := claudeTagState(mock)
			ws := st.workspaces["slws_test01"]
			if st.workspaceDeletes != 0 || ws == nil {
				return fmt.Errorf("destroy must leave the workspace in place (deletes sent: %d)", st.workspaceDeletes)
			}
			if ws.Settings.Enabled == nil || !*ws.Settings.Enabled {
				return fmt.Errorf("disable_on_destroy = false must leave Claude on")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_slack_workspace" "main" {
  slack_workspace_id = "T00000000"
  enabled            = true
  disable_on_destroy = false
}
`,
				Check: resource.TestCheckResourceAttr("anthropic_claude_tag_slack_workspace.main", "disable_on_destroy", "false"),
			},
		},
	})
}

func TestClaudeTagSlackWorkspaceResourceNotConnected(t *testing.T) {
	mock := newMockAnthropicServer(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_slack_workspace" "other" {
  slack_workspace_id = "T99999999"
  enabled            = true
}
`,
				ExpectError: regexp.MustCompile(`Claude Tag Slack Workspace Not Connected`),
			},
		},
	})
}

func TestClaudeTagSlackWorkspaceResourceImportRejectsBadID(t *testing.T) {
	mock := newMockAnthropicServer(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_slack_workspace" "main" {
  slack_workspace_id = "T00000000"
  enabled            = true
}
`,
			},
			{
				ResourceName:  "anthropic_claude_tag_slack_workspace.main",
				ImportState:   true,
				ImportStateId: "T00000000",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
		},
	})
}
