# Singleton per organization. Settings for members in no listed RBAC Group. Destroying it clears them.
resource "anthropic_claude_code_managed_settings_rbac_group_default" "this" {
  settings = jsonencode({
    permissions = {
      deny = ["WebFetch", "WebSearch"]
    }
  })
}
