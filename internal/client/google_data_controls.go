// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package client

import (
	"context"
	"net/http"
)

const (
	BetaGoogleManagedDataControls            = "google-managed-data-controls-2026-09-01"
	BetaUserProfileGoogleManagedDataControls = "user-profiles-2026-09-04," + BetaGoogleManagedDataControls
)

// GoogleBucketReference names a Cloud Storage bucket by the number of the project that holds it and its name.
type GoogleBucketReference struct {
	BucketName    string `json:"bucket_name"`
	ProjectNumber string `json:"project_number"`
}

// GoogleRegionStatus is one region's status for a control. Only the status type is decoded.
type GoogleRegionStatus struct {
	Type string `json:"type"`
}

// GoogleCMEKControl is the customer-managed encryption key control, "enabled" or "disabled".
type GoogleCMEKControl struct {
	Type           string                        `json:"type"`
	ExternalKeyIDs map[string]string             `json:"external_key_ids"`
	Status         map[string]GoogleRegionStatus `json:"status"`
}

// GoogleStorageControl is the customer-owned storage control, "enabled" or "disabled".
type GoogleStorageControl struct {
	Type    string                           `json:"type"`
	Buckets map[string]GoogleBucketReference `json:"buckets"`
	Status  map[string]GoogleRegionStatus    `json:"status"`
}

// GoogleDataControls is the data controls object for a Google Cloud project or a user profile.
type GoogleDataControls struct {
	ProjectNumber    string               `json:"project_number"`
	UserProfileID    string               `json:"user_profile_id"`
	BucketLabelValue string               `json:"bucket_label_value"`
	CMEK             GoogleCMEKControl    `json:"cmek"`
	Storage          GoogleStorageControl `json:"storage"`
	Type             string               `json:"type"`
	UpdatedAt        string               `json:"updated_at"`
}

// GoogleCMEKUpdate turns the CMEK control on or off. A nil map value removes that region's key.
type GoogleCMEKUpdate struct {
	Type           string             `json:"type"`
	ExternalKeyIDs map[string]*string `json:"external_key_ids,omitempty"`
}

// GoogleStorageUpdate turns the storage control on or off. A nil map value removes that region's bucket.
type GoogleStorageUpdate struct {
	Type    string                            `json:"type"`
	Buckets map[string]*GoogleBucketReference `json:"buckets,omitempty"`
}

// UpdateGoogleDataControlsRequest is the update body. A nil control is left as it is.
type UpdateGoogleDataControlsRequest struct {
	CMEK    *GoogleCMEKUpdate    `json:"cmek,omitempty"`
	Storage *GoogleStorageUpdate `json:"storage,omitempty"`
}

// rootPath builds a "/v1/..." path outside /v1/organizations.
func rootPath(segments ...string) (string, error) {
	return joinPath("/v1", segments...)
}

func withWorkspaceID(workspaceID string) RequestOption {
	return func(rc *requestConfig) {
		if workspaceID != "" {
			rc.headers.Set("anthropic-workspace-id", workspaceID)
		}
	}
}

// GetGoogleProjectDataControls reads a project's data controls
// (GET /v1/organizations/providers/google/projects/{project_number}/data_controls).
func (c *Client) GetGoogleProjectDataControls(ctx context.Context, projectNumber string) (*GoogleDataControls, error) {
	return c.googleProjectDataControls(ctx, http.MethodGet, projectNumber, nil)
}

// UpdateGoogleProjectDataControls updates a project's data controls
// (POST /v1/organizations/providers/google/projects/{project_number}/data_controls).
func (c *Client) UpdateGoogleProjectDataControls(ctx context.Context, projectNumber string, req UpdateGoogleDataControlsRequest) (*GoogleDataControls, error) {
	return c.googleProjectDataControls(ctx, http.MethodPost, projectNumber, req)
}

func (c *Client) googleProjectDataControls(ctx context.Context, method, projectNumber string, body any) (*GoogleDataControls, error) {
	p, err := Path("providers", "google", "projects", projectNumber, "data_controls")
	if err != nil {
		return nil, err
	}
	var out GoogleDataControls
	if err := c.Do(ctx, method, p, body, &out, WithBeta(BetaGoogleManagedDataControls)); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetUserProfileGoogleDataControls reads a user profile's data controls
// (GET /v1/user_profiles/{user_profile_id}/providers/google/data_controls).
func (c *Client) GetUserProfileGoogleDataControls(ctx context.Context, userProfileID, workspaceID string) (*GoogleDataControls, error) {
	return c.userProfileGoogleDataControls(ctx, http.MethodGet, userProfileID, workspaceID, nil)
}

// UpdateUserProfileGoogleDataControls updates a user profile's data controls
// (POST /v1/user_profiles/{user_profile_id}/providers/google/data_controls).
func (c *Client) UpdateUserProfileGoogleDataControls(ctx context.Context, userProfileID, workspaceID string, req UpdateGoogleDataControlsRequest) (*GoogleDataControls, error) {
	return c.userProfileGoogleDataControls(ctx, http.MethodPost, userProfileID, workspaceID, req)
}

func (c *Client) userProfileGoogleDataControls(ctx context.Context, method, userProfileID, workspaceID string, body any) (*GoogleDataControls, error) {
	p, err := rootPath("user_profiles", userProfileID, "providers", "google", "data_controls")
	if err != nil {
		return nil, err
	}
	var out GoogleDataControls
	if err := c.Do(ctx, method, p, body, &out, WithBeta(BetaUserProfileGoogleManagedDataControls), withWorkspaceID(workspaceID)); err != nil {
		return nil, err
	}
	return &out, nil
}
