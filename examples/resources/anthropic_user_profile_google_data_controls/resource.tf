# One per user profile. Destroying it leaves the profile's controls unchanged.
resource "anthropic_user_profile_google_data_controls" "example" {
  user_profile_id = "uprof_01J9ABCDEF"

  cmek_external_key_ids = {
    us = "ekey_01J9ABCDEF"
  }
}
