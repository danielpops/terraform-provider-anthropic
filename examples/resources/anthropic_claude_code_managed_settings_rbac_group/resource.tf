# Settings for members of one RBAC Group. Destroying it deletes the group's settings.
resource "anthropic_claude_code_managed_settings_rbac_group" "example" {
  rbac_group_id = anthropic_rbac_group.example.id
  settings = jsonencode({
    permissions = {
      deny = ["WebFetch"]
    }
  })
}
