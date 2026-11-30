# Manage the instructions of a Bundle created in claude.ai.
resource "anthropic_claude_tag_bundle" "example" {
  id           = "capp_00000000"
  instructions = <<-EOT
    Answer briefly and link to sources.
  EOT
}
