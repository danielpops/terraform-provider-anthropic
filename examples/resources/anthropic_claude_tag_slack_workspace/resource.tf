# Manage the settings of a Slack workspace already connected to Claude Tag in
# claude.ai. Import it and run a plan first to see what it stores: settings
# left out of the configuration are cleared.
resource "anthropic_claude_tag_slack_workspace" "example" {
  slack_workspace_id = "T00000000"

  enabled      = true
  model        = "claude-example-model"
  guest_policy = "restrict"
  instructions = <<-EOT
    Link to sources when you can.
  EOT
}
