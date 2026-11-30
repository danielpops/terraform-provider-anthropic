# One per Google Cloud project. Destroying it leaves the project's controls unchanged.
resource "anthropic_google_project_data_controls" "this" {
  project_number = "123456789012"

  cmek_external_key_ids = {
    us = "ekey_01J9ABCDEF"
  }

  storage_buckets = {
    us = {
      project_number = "123456789012"
      bucket_name    = "example-claude-data-us"
    }
  }
}
