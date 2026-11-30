# Singleton per organization. Destroying it leaves the mode and order unchanged.
resource "anthropic_claude_code_managed_settings_configuration" "this" {
  mode = "rbac_groups"

  # Groups listed here take precedence. Other groups with settings follow in their current order.
  rbac_group_order = [anthropic_claude_code_managed_settings_rbac_group.example.rbac_group_id]

  # Set the default settings before switching modes, so members in no listed group keep settings.
  depends_on = [anthropic_claude_code_managed_settings_rbac_group_default.this]
}
