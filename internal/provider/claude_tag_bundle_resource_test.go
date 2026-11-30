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

func checkMockBundleInstructions(mock *mockAnthropicServer, want *string, wantUpdates int) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		st := claudeTagState(mock)
		got := st.bundles["capp_test01"].Instructions
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			return fmt.Errorf("bundle instructions: got %v, want %v", got, want)
		}
		if wantUpdates >= 0 && st.bundleUpdates != wantUpdates {
			return fmt.Errorf("bundle updates: got %d, want %d", st.bundleUpdates, wantUpdates)
		}
		return nil
	}
}

func TestClaudeTagBundleResource(t *testing.T) {
	mock := newMockAnthropicServer(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             checkMockBundleInstructions(mock, new("Keep these."), -1),
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = <<-EOT
    Answer briefly.
  EOT
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_tag_bundle.example", "instructions", "Answer briefly.\n"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_bundle.example", "display_name", "Example"),
					resource.TestCheckResourceAttr("anthropic_claude_tag_bundle.example", "description", "Example bundle"),
					resource.TestCheckResourceAttrSet("anthropic_claude_tag_bundle.example", "created_at"),
					checkMockBundleInstructions(mock, new("Answer briefly."), 1),
				),
			},
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = "Use full sentences."
}

data "anthropic_claude_tag_bundle" "one" {
  id         = anthropic_claude_tag_bundle.example.id
  depends_on = [anthropic_claude_tag_bundle.example]
}

data "anthropic_claude_tag_bundles" "all" {
  depends_on = [anthropic_claude_tag_bundle.example]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_tag_bundle.example", "instructions", "Use full sentences."),
					resource.TestCheckResourceAttr("data.anthropic_claude_tag_bundle.one", "instructions", "Use full sentences."),
					resource.TestCheckResourceAttr("data.anthropic_claude_tag_bundles.all", "bundles.0.instructions", "Use full sentences."),
					checkMockBundleInstructions(mock, new("Use full sentences."), 2),
				),
			},
			{
				ResourceName:      "anthropic_claude_tag_bundle.example",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:  "anthropic_claude_tag_bundle.example",
				ImportState:   true,
				ImportStateId: "capp_test01/targets",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id = "capp_test01"
}

data "anthropic_claude_tag_bundle" "one" {
  id         = anthropic_claude_tag_bundle.example.id
  depends_on = [anthropic_claude_tag_bundle.example]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("anthropic_claude_tag_bundle.example", "instructions"),
					resource.TestCheckNoResourceAttr("data.anthropic_claude_tag_bundle.one", "instructions"),
					checkMockBundleInstructions(mock, nil, 3),
				),
			},
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = "Keep these."
}
`,
				Check: checkMockBundleInstructions(mock, new("Keep these."), 4),
			},
		},
	})
}

func TestClaudeTagBundleResourceNotFound(t *testing.T) {
	mock := newMockAnthropicServer(t)
	config := mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = "Answer briefly."
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					delete(claudeTagState(mock).bundles, "capp_test01")
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestClaudeTagBundleResourceAdoptWithInstructions(t *testing.T) {
	mock := newMockAnthropicServer(t)
	config := mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id = "capp_test01"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					st := claudeTagState(mock)
					b := st.bundles["capp_test01"]
					b.Instructions = new("Set in claude.ai.")
					st.bundles["capp_test01"] = b
				},
				Config:      config,
				ExpectError: regexp.MustCompile(`Claude Tag Bundle Has Instructions`),
			},
			// The failed create left the instructions in place. With none, create adopts without a write.
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					st := claudeTagState(mock)
					if got := st.bundles["capp_test01"].Instructions; got == nil || *got != "Set in claude.ai." || st.bundleUpdates != 0 {
						t.Errorf("failed create changed the bundle: %v, updates %d", got, st.bundleUpdates)
					}
					b := st.bundles["capp_test01"]
					b.Instructions = nil
					st.bundles["capp_test01"] = b
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_tag_bundle.example", "display_name", "Example"),
					checkMockBundleInstructions(mock, nil, 0),
				),
			},
		},
	})
}

func TestClaudeTagBundleResourceAdoptDoesNotOverwrite(t *testing.T) {
	mock := newMockAnthropicServer(t)
	configWith := func(instructions string) string {
		return mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = %q
}
`, instructions)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					st := claudeTagState(mock)
					b := st.bundles["capp_test01"]
					b.Instructions = new("Set in claude.ai.")
					st.bundles["capp_test01"] = b
				},
				Config:      configWith("Answer briefly."),
				ExpectError: regexp.MustCompile(`Claude Tag Bundle Has Instructions`),
			},
			// The same instructions adopt without a write.
			{
				Config: configWith("Set in claude.ai.\n"),
				Check:  checkMockBundleInstructions(mock, new("Set in claude.ai."), 0),
			},
		},
	})
}

func TestClaudeTagBundleResourceRejectsBlankInstructions(t *testing.T) {
	mock := newMockAnthropicServer(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: mock.providerConfig() + `
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_test01"
  instructions = "   "
}
`,
			ExpectError: regexp.MustCompile(`must not be only whitespace`),
		}},
	})
}
