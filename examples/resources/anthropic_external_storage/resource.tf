# Amazon S3 bucket. Set activate = true once the bucket's IAM setup is in place.
resource "anthropic_external_storage" "aws" {
  display_name = "Inference data (AWS)"
  activate     = true
  provider_config = {
    type        = "aws"
    bucket_name = "example-bucket"
    region      = "us-east-1"
    account_id  = "111122223333"
  }
}

# Google Cloud Storage bucket bound to one user profile.
resource "anthropic_external_storage" "gcp" {
  display_name    = "Inference data (GCP)"
  user_profile_id = "uprof_01J9ABCDEF"
  provider_config = {
    type           = "gcp"
    bucket_name    = "example-gcs-bucket"
    region         = "us-east5"
    project_number = "123456789012"
  }
}
